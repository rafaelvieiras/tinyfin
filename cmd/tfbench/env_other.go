//go:build !linux

package main

func diskClassForPath(path string) string { return "unknown" }
