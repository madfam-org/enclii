// Package buildinfo carries what the image build stamps into the binary.
package buildinfo

// Commit is the full git SHA the binary was built from. The image build sets
// it with -ldflags "-X"; it is empty in a binary built any other way.
//
// It is what lets the deploy pipeline tell that a pinned image is the one
// answering, from outside the cluster and without a cluster credential.
var Commit string
