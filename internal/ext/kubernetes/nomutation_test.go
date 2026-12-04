//go:build !mutation

package kubernetes

// underMutation is false outside the mutation tag (mutation_test.go).
const underMutation = false
