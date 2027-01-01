package agent

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/certs"
)

// cmCertificate is the part of a cert-manager Certificate the agent reads (cert-manager.io/v1).
type cmCertificate struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		SecretName string   `json:"secretName"`
		CommonName string   `json:"commonName"`
		DNSNames   []string `json:"dnsNames"`
		PrivateKey *struct {
			Algorithm string `json:"algorithm"`
			Size      int    `json:"size"`
		} `json:"privateKey"`
	} `json:"spec"`
	Status struct {
		NotBefore *time.Time `json:"notBefore"`
		NotAfter  *time.Time `json:"notAfter"`
	} `json:"status"`
}

// tlsSecret decodes tls.crt only: the key is skipped by the decoder and never kept.
type tlsSecret struct {
	Metadata objectMeta `json:"metadata"`
	Data     struct {
		Crt []byte `json:"tls.crt"`
	} `json:"data"`
}

// certShare keeps the certificates of a cluster up to the limits of a report. Over them, the
// namespace that takes the most loses its last ones, so none leaves the others out.
type certShare struct {
	ns               map[string]*nsCerts
	n, size, dropped int
}

type nsCerts struct {
	list []agentapi.Certificate
	size int
}

func (s *certShare) add(c agentapi.Certificate) {
	ns := s.ns[c.Namespace]
	if ns == nil {
		ns = &nsCerts{}
		s.ns[c.Namespace] = ns
	}
	ns.list = append(ns.list, c)
	s.count(ns, 1, certSize(c))
	for s.n > maxHostCerts || s.size > maxCertBytes {
		var most *nsCerts
		for _, x := range s.ns {
			if most == nil || x.size > most.size {
				most = x
			}
		}
		last := len(most.list) - 1
		s.count(most, -1, -certSize(most.list[last]))
		most.list = most.list[:last]
		s.dropped++
	}
}

func (s *certShare) count(ns *nsCerts, n, size int) {
	ns.size += size
	s.size += size
	s.n += n
}

// takeSecret removes the certificate of a secret and returns it.
func (s *certShare) takeSecret(namespace, name string) (agentapi.Certificate, bool) {
	ns := s.ns[namespace]
	if ns == nil {
		return agentapi.Certificate{}, false
	}
	for i, c := range ns.list {
		if c.Source == agentapi.CertK8sSecret && c.Name == name {
			ns.list = slices.Delete(ns.list, i, i+1)
			s.count(ns, -1, -certSize(c))
			return c, true
		}
	}
	return agentapi.Certificate{}, false
}

// certificates adds the cert-manager Certificates and, with TLSSecrets, the certificates of the
// kubernetes.io/tls secrets. A Certificate whose secret was read takes its metadata.
func (k *KubeCluster) certificates(ctx context.Context, r *agentapi.Report) error {
	found := &certShare{ns: map[string]*nsCerts{}}
	if k.TLSSecrets {
		err := list(ctx, k, "/api/v1/secrets?limit=50&fieldSelector=type%3Dkubernetes.io%2Ftls", func(s tlsSecret) {
			leaf, err := certs.Leaf(certs.ParsePEM(s.Data.Crt))
			if err != nil || s.Metadata.Name == "" {
				return
			}
			c := toAPI(leaf.Info, agentapi.CertK8sSecret)
			c.Namespace, c.Name = s.Metadata.Namespace, s.Metadata.Name
			found.add(c)
		})
		var apiErr *apiError
		if errors.As(err, &apiErr) || ctx.Err() != nil {
			return err
		}
		// Users of the cluster choose how large and slow these are: the rest of the report goes on.
		if err != nil {
			k.log().Warn("not every TLS secret was read", "err", err)
		}
	}
	err := list(ctx, k, "/apis/cert-manager.io/v1/certificates", func(cm cmCertificate) {
		if cm.Metadata.Name == "" {
			return
		}
		c, ok := found.takeSecret(cm.Metadata.Namespace, cm.Spec.SecretName)
		if !ok {
			c = fromCertManager(cm)
		}
		c.Source, c.Namespace, c.Name = agentapi.CertCertManager, cm.Metadata.Namespace, cm.Metadata.Name
		found.add(c)
	})
	var apiErr *apiError
	// Without the CRD, or with a chart older than the RBAC rule, there is nothing to read.
	switch {
	case err == nil:
	case errors.As(err, &apiErr):
		if apiErr.Status != http.StatusNotFound && apiErr.Status != http.StatusForbidden {
			return err
		}
	case ctx.Err() != nil:
		return err
	default:
		k.log().Warn("not every cert-manager Certificate was read", "err", err)
	}
	if found.dropped > 0 {
		k.log().Warn("certificates over the limits of a report were left out, from the namespaces with the most", "count", found.dropped)
	}
	for _, ns := range found.ns {
		r.Certificates = append(r.Certificates, ns.list...)
	}
	sort.Slice(r.Certificates, func(i, j int) bool {
		a, b := r.Certificates[i], r.Certificates[j]
		return a.Source+a.Namespace+"\x00"+a.Name < b.Source+b.Namespace+"\x00"+b.Name
	})
	return nil
}

// fromCertManager describes a Certificate from what it asks for; it has no fingerprint.
func fromCertManager(cm cmCertificate) agentapi.Certificate {
	c := agentapi.Certificate{}
	for _, n := range append([]string{cm.Spec.CommonName}, cm.Spec.DNSNames...) {
		if n = strings.ToLower(strings.TrimSpace(n)); okText(n) && len(c.SANs) < certs.MaxSANs && !contains(c.SANs, n) {
			c.SANs = append(c.SANs, n)
		}
	}
	if cm.Status.NotAfter != nil {
		c.NotAfter = cm.Status.NotAfter.UTC()
	}
	if cm.Status.NotBefore != nil {
		c.NotBefore = cm.Status.NotBefore.UTC()
	}
	if pk := cm.Spec.PrivateKey; pk != nil {
		switch strings.ToUpper(pk.Algorithm) {
		case "RSA":
			c.KeyAlgorithm, c.KeyBits = certs.KeyRSA, pk.Size
			if c.KeyBits == 0 {
				c.KeyBits = 2048
			}
		case "ECDSA":
			c.KeyAlgorithm, c.KeyBits = certs.KeyECDSA, pk.Size
			if c.KeyBits == 0 {
				c.KeyBits = 256
			}
		case "ED25519":
			c.KeyAlgorithm = certs.KeyEd25519
		}
	}
	return c
}

// certSize is about what a certificate takes in memory.
func certSize(c agentapi.Certificate) int {
	n := 512 + len(c.Subject) + len(c.Issuer)
	for _, s := range c.SANs {
		n += len(s) + 16
	}
	return n
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
