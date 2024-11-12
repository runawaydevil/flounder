package main

import (
	"log/slog"
	"os"

	"github.com/gorilla/sessions"
)

var config Config // global var to hold static configuration

var SoftwareVersion = "0.1.1"

var programLevel = new(slog.LevelVar)

var log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: programLevel}))

func main() {
	initializeDB()
	cookie := generateCookieKeyIfDNE()
	SessionStore = sessions.NewCookieStore(cookie)
	refreshDomainMap()
	views = loadTemplates()
	runHTTPServer()
}
