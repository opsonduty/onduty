package main

// Bundled root CAs (Mozilla's set, maintained by the Go team) so the LLM call
// works on minimal servers and containers without a CA store. They are used
// only when the system has no root CAs; an existing system store, including
// a corporate CA for a TLS-inspecting proxy, always takes precedence.
import _ "golang.org/x/crypto/x509roots/fallback"
