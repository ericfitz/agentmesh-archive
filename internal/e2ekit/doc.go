// Package e2ekit is the test-only kit the end-to-end packages share (ADR 0030
// plan 3, Task 27): running and supervising the built binaries, building them,
// loading the OpenAPI document from the tree, the validating proxy, the human
// administrator fixture, the request-example replay and the Arazzo workflow
// run.
//
// It is client-clean: it imports internal/respcheck, internal/arazzotest,
// internal/oidctest, internal/auth/assertion, internal/auth/keys,
// internal/bus/remote and internal/gen (the token exchange of HumanFx),
// kin-openapi and the standard library, and no server, generated-spec, token
// or server command package, so it builds and tests natively on every host. A
// test drives a server through a Target (a URL and the host commands), so the
// same rows and workflows run against an image or an in-process server. Each
// package runs the rows and workflows of the targets it supplies and skips the
// others; internal/e2ekit's own tests hold the coverage of the whole table. The
// package is not linked by any binary (rule m4).
package e2ekit
