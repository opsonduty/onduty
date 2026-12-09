// Package playbooks holds onduty's built-in playbooks, embedded in the binary.
package playbooks

import "embed"

// FS contains every built-in playbook (*.yaml).
//
//go:embed *.yaml
var FS embed.FS
