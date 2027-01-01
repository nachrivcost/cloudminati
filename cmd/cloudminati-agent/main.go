// Command cloudminati-agent collects host and cluster metadata for Cloudminati.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/caps"
	"github.com/nachrivcost/cloudminati/internal/imagescan"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cloudminati-agent:", err)
		os.Exit(1)
	}
}

func run() error {
	dryRun := flag.Bool("dry-run", false, "print the report that would be sent and exit, without sending it")
	once := flag.Bool("once", false, "send one report and exit")
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *version {
		fmt.Println(agent.Version)
		return nil
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := caps.Raise(); err != nil {
		return fmt.Errorf("raise capabilities: %w", err)
	}
	cfg, err := agent.Load(os.Getenv, *dryRun)
	if err != nil {
		return err
	}
	var collector agent.Collector
	if cfg.Kind == agentapi.KindCluster {
		kc := &agent.KubeCluster{ID: cfg.ClusterID, Name: cfg.ClusterName, TLSSecrets: cfg.TLSSecrets, Log: log}
		if cfg.PullSecrets {
			kc.PullSecrets = &agent.PullSecretScans{TmpLimit: cfg.ScanTmpLimit, Memory: cfg.ScanMemory, Timeout: 10 * time.Minute, Budget: time.Hour,
				Transport: agent.RegistryTransport(cfg.PullAllowHTTP), Log: log}
			log.Warn("pull secrets mode: the agent reads the imagePullSecrets of the pods to scan their images in the cluster")
		}
		if cfg.TLSSecrets {
			log.Warn("TLS secrets mode: the agent lists the kubernetes.io/tls secrets; only certificate metadata leaves the cluster")
		}
		collector = kc
	} else {
		var containers agent.Collector = agent.DockerContainers{Root: cfg.HostRoot, DataRoot: cfg.DockerDataRoot}
		if cfg.Privileged {
			containers = agent.PrivilegedContainers{Socket: cfg.DockerSocket, Memory: cfg.ScanMemory, Log: log}
			log.Warn("privileged mode: the agent uses the Docker socket, which is equivalent to root on the host")
		}
		collector = agent.Collectors{agent.HostIdentity{Root: cfg.HostRoot},
			agent.HostInventory{Root: cfg.HostRoot, Memory: cfg.ScanMemory, Log: log}, containers,
			agent.HostCertificates{Root: cfg.HostRoot, Extra: cfg.CertPaths}}
	}
	a, err := agent.New(cfg, collector, log)
	if err != nil {
		return err
	}
	if cfg.Kind == agentapi.KindHost {
		// The cluster agent reads only the Kubernetes API: it mounts nothing of the node.
		restricted, err := agent.Check(cfg.HostRoot, cfg.Privileged)
		if err != nil && !*dryRun {
			return err
		}
		if err != nil {
			log.Warn("this container would refuse to report", "err", err)
		}
		if restricted {
			log.Warn("restricted mode: without CAP_DAC_READ_SEARCH, private paths are not inventoried")
		}
		a.SetRestricted(restricted)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *dryRun {
		return a.DryRun(ctx, os.Stdout)
	}
	if *once {
		r, err := a.Build(ctx)
		if err != nil {
			return err
		}
		_, err = a.Send(ctx, r)
		return err
	}
	dest := ""
	if cfg.Bucket != nil {
		dest = cfg.Bucket.String()
	} else {
		dest = cfg.IngestURL.String()
	}
	imagescan.CleanTemp()
	log.Info("starting", "version", agent.Version, "kind", cfg.Kind, "destination", dest,
		"interval", cfg.Interval.String(), "report_paths", cfg.ReportPaths)
	return a.Run(ctx)
}
