package main

import "net"

// dialIPC connects to mpv's pipe, served by mpv as this user (dialOwnPipe).
func dialIPC(path string) (net.Conn, error) { return dialOwnPipe(path) }
