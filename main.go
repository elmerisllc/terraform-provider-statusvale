// Terraform provider for Status Vale (https://statusvale.com): status pages, services, probes and webhooks, through the management API.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/elmerisllc/terraform-provider-statusvale/internal/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-name statusvale

// version is set by the release build: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run with support for debuggers such as delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/elmerisllc/statusvale",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
