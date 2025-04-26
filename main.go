package main

import (
	"flag"

	"log"
	"os"
	"sync"

	"github.com/gorilla/sessions"
)

var c Config // global var to hold static configuration

func main() {
	configPath := flag.String("c", "flounder.toml", "path to config file") // doesnt work atm
	flag.Parse()
	var err error
	c, err = getConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	log.SetOutput(os.Stdout)

	initializeDB()

	cookie := generateCookieKeyIfDNE()
	SessionStore = sessions.NewCookieStore(cookie)
	// load domains in memory
	refreshDomainMap()

	wg := new(sync.WaitGroup)
	wg.Add(3)
	go func() {
		runHTTPServer()
		wg.Done()
	}()
	go func() {
		runGeminiServer()
		wg.Done()
	}()
	go func() {
		runSFTPServer()
		wg.Done()
	}()
	go func() {
		runFingerServer()
		wg.Done()
	}()
	wg.Wait()
}
