// Package deploy holds the files a hub is deployed with, built into the
// firelink program so `firelink setup` works without a dist directory.
package deploy

import _ "embed"

// Unit is firelink.service, the systemd unit.
//
//go:embed firelink.service
var Unit []byte

// ExampleConfig is config.example.toml.
//
//go:embed config.example.toml
var ExampleConfig []byte
