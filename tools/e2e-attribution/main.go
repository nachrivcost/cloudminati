// Command e2e-attribution provokes changes with known identities in lab accounts and checks that
// Cloudminati attributes each one to the right author. It creates and deletes
// real resources: run it by hand against lab accounts only. It is a test tool and is not shipped.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"
)

// lab is one cloud account of the battery.
type lab interface {
	Name() string
	// Phases run in order, each followed by a sync; a phase returns what it changed.
	Phases() []phase
	// Cleanup deletes everything the battery created, also after a failed or interrupted run.
	Cleanup(ctx context.Context) error
}

type phase struct {
	Name string
	Run  func(ctx context.Context) ([]expect, error)
}

type options struct {
	settle, poll, timeout time.Duration
}

func main() {
	var (
		base       = flag.String("url", "http://localhost:18080", "Cloudminati URL")
		awsAccount = flag.Int64("aws-account", 0, "Cloudminati id of the AWS lab account (0 skips AWS)")
		awsProfile = flag.String("aws-profile", "", "AWS profile of the person identity (an IAM user)")
		awsRegion  = flag.String("aws-region", "eu-west-1", "AWS region of the lab resources")
		gcpAccount = flag.Int64("gcp-account", 0, "Cloudminati id of the GCP lab project (0 skips GCP)")
		gcpZone    = flag.String("gcp-zone", "europe-west1-b", "GCP zone of the lab resources")
		gcpPerson  = flag.String("gcp-person", "", "email of the ADC user (the person identity)")
		gcpMachine = flag.String("gcp-machine-sa", "", "service account the ADC user can impersonate (empty skips the machine identity)")
		settle     = flag.Duration("settle", 5*time.Minute, "wait after a phase for the audit logs to deliver its events")
		poll       = flag.Duration("poll", 3*time.Minute, "wait between syncs while attributions are pending")
		timeout    = flag.Duration("timeout", 25*time.Minute, "give up on a phase after this long")
		cleanOnly  = flag.Bool("cleanup", false, "only delete leftovers of a previous run")
	)
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, log, settings{
		base: *base, awsAccount: *awsAccount, awsProfile: *awsProfile, awsRegion: *awsRegion,
		gcpAccount: *gcpAccount, gcpZone: *gcpZone, gcpPerson: *gcpPerson, gcpMachine: *gcpMachine,
		opts: options{settle: *settle, poll: *poll, timeout: *timeout}, cleanOnly: *cleanOnly,
	}); err != nil {
		log.Error("e2e-attribution", "err", err)
		os.Exit(1)
	}
}

type settings struct {
	base, awsProfile, awsRegion, gcpZone, gcpPerson, gcpMachine string
	awsAccount, gcpAccount                                      int64
	opts                                                        options
	cleanOnly                                                   bool
}

var errFailed = errors.New("some changes were not attributed as expected")

func run(ctx context.Context, log *slog.Logger, cfg settings) error {
	email, password := os.Getenv("CLOUDMINATI_E2E_EMAIL"), os.Getenv("CLOUDMINATI_E2E_PASSWORD")
	if email == "" || password == "" {
		return errors.New("set CLOUDMINATI_E2E_EMAIL and CLOUDMINATI_E2E_PASSWORD (an administrator)")
	}
	c, err := login(ctx, cfg.base, email, password)
	if err != nil {
		return err
	}
	type target struct {
		lab lab
		acc account
	}
	var targets []target
	if cfg.awsAccount != 0 {
		acc, err := c.account(ctx, cfg.awsAccount)
		if err != nil {
			return err
		}
		l, err := newAWSLab(ctx, log, acc.ExternalID, cfg.awsProfile, cfg.awsRegion)
		if err != nil {
			return err
		}
		targets = append(targets, target{l, acc})
	}
	if cfg.gcpAccount != 0 {
		acc, err := c.account(ctx, cfg.gcpAccount)
		if err != nil {
			return err
		}
		l, err := newGCPLab(ctx, log, acc.ExternalID, cfg.gcpZone, cfg.gcpPerson, cfg.gcpMachine)
		if err != nil {
			return err
		}
		targets = append(targets, target{l, acc})
	}
	if len(targets) == 0 {
		return errors.New("nothing to do: pass -aws-account and/or -gcp-account")
	}
	failed := false
	for _, t := range targets {
		// Cleanup must run even if ctx was cancelled.
		cleanup := func() {
			if err := t.lab.Cleanup(context.WithoutCancel(ctx)); err != nil {
				log.Error("cleanup", "lab", t.lab.Name(), "err", err)
				failed = true
			}
		}
		if cfg.cleanOnly {
			cleanup()
			continue
		}
		if t.acc.Status != "active" {
			return fmt.Errorf("account %d (%s) is %s; the battery needs an active account", t.acc.ID, t.acc.Name, t.acc.Status)
		}
		results, err := runLab(ctx, log, c, t.lab, t.acc, cfg.opts)
		cleanup()
		for _, r := range results {
			fmt.Println(r)
			failed = failed || !r.OK
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.lab.Name(), err)
		}
	}
	if failed {
		return errFailed
	}
	return nil
}

func runLab(ctx context.Context, log *slog.Logger, c *client, l lab, acc account, o options) ([]result, error) {
	// A sync before the first phase, so that the first phase's resources are new to Cloudminati.
	if err := c.sync(ctx, acc.ID); err != nil {
		return nil, err
	}
	var all []result
	for _, p := range l.Phases() {
		log.Info("phase", "lab", l.Name(), "phase", p.Name)
		exps, err := p.Run(ctx)
		if err != nil {
			return all, fmt.Errorf("phase %s: %w", p.Name, err)
		}
		rs, err := await(ctx, log, c, acc, exps, o)
		for i := range rs {
			rs[i].Lab, rs[i].Phase = l.Name(), p.Name
		}
		all = append(all, rs...)
		if err != nil {
			return all, fmt.Errorf("phase %s: %w", p.Name, err)
		}
	}
	return all, nil
}

// await syncs until every expectation is attributed or the phase times out.
func await(ctx context.Context, log *slog.Logger, c *client, acc account, exps []expect, o options) ([]result, error) {
	if err := sleep(ctx, o.settle); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(o.timeout)
	for {
		if err := c.sync(ctx, acc.ID); err != nil {
			return nil, err
		}
		// The audit read is queued after the sync.
		if err := sleep(ctx, 30*time.Second); err != nil {
			return nil, err
		}
		rs := make([]result, len(exps))
		pending := 0
		for i, e := range exps {
			rs[i] = result{expect: e}
			id, ok, err := c.resourceID(ctx, acc, e.NativeID)
			if err != nil {
				return nil, err
			}
			if !ok {
				rs[i].verdict = verdict{Pending: true, Detail: "resource not inventoried yet"}
			} else {
				evs, err := c.events(ctx, id)
				if err != nil {
					return nil, err
				}
				rs[i].verdict = judge(e, evs)
			}
			if rs[i].Pending {
				pending++
			}
		}
		if pending == 0 || time.Now().After(deadline) {
			return rs, nil
		}
		log.Info("waiting for attributions", "pending", pending)
		if err := sleep(ctx, o.poll); err != nil {
			return rs, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
