// SPDX-License-Identifier: EUPL-1.2

// Command terraform-provider-alvenia is the Terraform and OpenTofu provider of Alvenia.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/alvenia-am/terraform-provider-alvenia/internal/provider"
)

//go:generate go tool tfplugindocs generate --provider-name alvenia

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run the provider for a debugger to attach to")
	flag.Parse()
	err := providerserver.Serve(
		context.Background(),
		provider.New(version),
		providerserver.ServeOpts{
			Address: "registry.terraform.io/alvenia-am/alvenia",
			Debug:   *debug,
		},
	)
	if err != nil {
		log.Fatal(err)
	}
}
