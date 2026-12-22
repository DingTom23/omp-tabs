package main

import (
	"os"
	"strings"
)

func language() string {
	switch strings.ToLower(os.Getenv("OMP_TABS_LANG")) {
	case "en":
		return "en"
	case "zh":
		return "zh"
	}
	return systemLanguage()
}

var uiLanguage = language()

func local(zh, en string) string {
	if uiLanguage == "zh" {
		return zh
	}
	return en
}
