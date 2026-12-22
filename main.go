package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/pheerlessliter/terraform-provider-clusterfuck-clm/internal/provider"
)

var version = "dev" // set at release

func main() {
	debug := flag.Bool("debug", false, "wait for a debugger")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/pheerlessliter/clusterfuck-clm",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
