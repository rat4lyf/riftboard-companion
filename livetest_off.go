//go:build !livetest

package main

// The normal companion build has no local test server.
const liveTestBuild = false

func runLiveTest() {}
