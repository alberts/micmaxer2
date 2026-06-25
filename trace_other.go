//go:build !darwin

package main

func initTraceLogging() {}

func traceEvent(format string, args ...any) {}
