//go:build !darwin && !linux

package main

func urlEvents() <-chan string { return nil }

func openedByHand() <-chan struct{} { return nil }

func runMain(app func()) { app() }
