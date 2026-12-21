package main

/*
#cgo CFLAGS: -x objective-c -fmodules
#cgo LDFLAGS: -framework Cocoa
void runURLLoop(void);
*/
import "C"

import (
	"log"
	"runtime"
)

// macOS hands acestream:// links to an app as Apple Events, not arguments.
var urls = make(chan string, 8)

// goURLEvent runs on Cocoa's main thread, which must never wait: with the
// app closing (swapping an update in) nobody reads urls, and a blocked main
// thread would hang the app. A link that finds no room is dropped.
//
//export goURLEvent
func goURLEvent(u *C.char) {
	select {
	case urls <- C.GoString(u):
	default:
		log.Print("a link arrived while the app could not take it; it is dropped")
	}
}

// byHand closes once macOS says the app was opened by hand, not for a link.
var byHand = make(chan struct{})

func openedByHand() <-chan struct{} { return byHand }

// goOpenedByHand runs once, from Cocoa's main thread.
//
//export goOpenedByHand
func goOpenedByHand() { close(byHand) }

//export goTerminate
func goTerminate() { endApp() }

// Cocoa must own the main thread.
func init() { runtime.LockOSThread() }

func urlEvents() <-chan string { return urls }

// runMain runs app in a goroutine and gives the main thread to Cocoa.
func runMain(app func()) {
	go app()
	C.runURLLoop()
}
