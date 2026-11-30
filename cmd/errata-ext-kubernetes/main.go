// Command errata-ext-kubernetes is errata's Kubernetes provider plugin:
// errata runs it once for each request of plugin protocol 2, with the
// request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). It provides render, which internal/ext/kubernetes
// does with Helm's and Kustomize's libraries, and read and predict, which
// internal/ext/kubernetes/cluster does with client-go and which this main
// hands to the render package, so that package links none of it (ADR 0025).
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/kubernetes"
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster"
)

func main() {
	os.Exit(kubernetes.Main(os.Stdin, os.Stdout, os.Stderr, kubernetes.Online{Env: cluster.Env, Read: cluster.Read, Predict: cluster.Predict}))
}
