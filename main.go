package main

import (
	"github.com/gorilla/sessions"
)

var config Config // global var to hold static configuration

var SoftwareVersion = "0.1.1"

func main() {
	initializeDB()
	cookie := generateCookieKeyIfDNE()
	SessionStore = sessions.NewCookieStore(cookie)
	refreshDomainMap()
	runHTTPServer()
}
