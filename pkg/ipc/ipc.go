// Package ipc integrates fragmind-pigeon for multi-agent coordination.
//
// It maps code entities to COI concept IDs, publishes graph and field
// updates via shared-memory rings, and syncs hypervectors via LOA
// zero-copy transfer. Optional: single-agent mode works without pigeon.
package ipc
