package main

import "syscall"

// systemLanguage is the language of Windows' own menus and dialogs.
func systemLanguage() string {
	id, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	if id&0x3ff == 0x0a { // LANG_SPANISH, in any of its countries
		return "es"
	}
	return "en"
}
