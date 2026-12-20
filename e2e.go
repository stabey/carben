//go:build e2e

// Builds tagged e2e can be driven from the shell with mygo-automation, for
// checking the interface. Release builds leave this out.
package main

import _ "github.com/egoist/mygo/plugins/automation"
