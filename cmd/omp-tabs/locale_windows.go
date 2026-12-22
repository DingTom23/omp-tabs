package main

import "golang.org/x/sys/windows"

func systemLanguage() string {
	// The low ten bits are the primary language regardless of sublanguage.
	id, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	if id&0x3ff == 4 {
		return "zh"
	}
	return "en"
}
