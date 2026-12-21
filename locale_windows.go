package main

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func language() string {
	switch strings.ToLower(os.Getenv("OMP_TABS_LANG")) {
	case "en":
		return "en"
	case "zh":
		return "zh"
	}
	// The low ten bits are the primary language regardless of sublanguage.
	id, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	if id&0x3ff == 4 {
		return "zh"
	}
	return "en"
}

var uiLanguage = language()

func local(zh, en string) string {
	if uiLanguage == "zh" {
		return zh
	}
	return en
}
