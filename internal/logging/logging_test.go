package logging_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/logging"
)

type creds struct{ URL string }

func TestRedaction(t *testing.T) {
	const secret = "s3cr3t-value"
	for _, format := range []string{"json", "text"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			log, err := logging.New(&buf, "debug", format, []string{secret})
			if err != nil {
				t.Fatal(err)
			}

			log.Info("message with " + secret)
			log.Info("string attr", "v", "x"+secret+"y")
			log.Error("error attr", "err", fmt.Errorf("connect: %w", errors.New(secret)))
			log.Info("struct attr", "c", creds{URL: secret})
			log.Info("group", slog.Group("g", slog.String("v", secret)))
			log.With("v", secret).WithGroup("g").Info("with attrs", "w", secret)

			out := buf.String()
			if strings.Contains(out, secret) {
				t.Fatalf("secret found in output:\n%s", out)
			}
			if got := strings.Count(out, logging.Redacted); got != 7 {
				t.Errorf("redactions = %d, want 7:\n%s", got, out)
			}
		})
	}
}

func TestNoSecrets(t *testing.T) {
	var buf bytes.Buffer
	log, err := logging.New(&buf, "info", "json", []string{""})
	if err != nil {
		t.Fatal(err)
	}
	log.Info("hello")
	if !strings.Contains(buf.String(), `"msg":"hello"`) {
		t.Errorf("output = %s", buf.String())
	}
}
