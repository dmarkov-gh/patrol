// Package clusters is the cluster role: the cluster's name and the argv that loads an image into it, filled by the
// provider the caller passes.
package clusters

import "errors"

// ErrConfig: no provider is given.
var ErrConfig = errors.New("cluster is not configured")

// Cluster is what a provider does for the local cluster.
type Cluster interface {
	// Name is the cluster behind the first of the kube contexts it owns.
	Name(contexts []string) (string, error)
	// LoadArgv is the argv that loads a local image into the cluster name.
	LoadArgv(img, name string) ([]string, error)
}

// Name is c's Name.
func Name(c Cluster, contexts []string) (string, error) {
	if c == nil {
		return "", ErrConfig
	}

	return c.Name(contexts)
}

// LoadArgv is c's LoadArgv.
func LoadArgv(c Cluster, img, name string) ([]string, error) {
	if c == nil {
		return nil, ErrConfig
	}

	return c.LoadArgv(img, name)
}
