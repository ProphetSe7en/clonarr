//go:build !linux || !(amd64 || arm64)

package main

// useGetrandomFallback does nothing outside the Linux image.
func useGetrandomFallback() {}
