package mcpserver

import "github.com/zalando/go-keyring"

// Tests never touch the real login keyring of the machine they run on.
func init() { keyring.MockInit() }
