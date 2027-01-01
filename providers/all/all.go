// Package all is the distribution list of providers compiled into the server.
package all

import (
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/providers/aws"
	"github.com/nachrivcost/cloudminati/providers/gcp"
)

// Providers returns the providers of this distribution. Adding one is one line here.
func Providers() []provider.Provider {
	return []provider.Provider{
		aws.New(aws.Config{}),
		gcp.New(gcp.Config{}),
	}
}
