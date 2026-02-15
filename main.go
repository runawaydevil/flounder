//go:debug http2server=0
package main

import (
	"flag"
	"math/rand"
	"net/http"
	"time"

	"log"
	"os"
	"sync"

	"github.com/gorilla/sessions"
)

var c Config     // global var to hold static configuration
var Debug string // debug mode
var StartTime time.Time

var BuildCommit string // version

func init() {
	rand.Seed(time.Now().UnixNano())
}

func main() {
	dbfile := flag.String("c", "flounder.db", "path to db file") // doesnt work atm
	host := flag.String("host", "", "override host (e.g. flounder.alexwennerberg.com)")
	backup := flag.Bool("backup", false, "run database backup and exit")
	flag.Parse()
	StartTime = time.Now()
	var err error
	c, err = getConfig()
	if BuildCommit != "" {
		BuildCommit = BuildCommit[:7]
		c.BuildCommit = BuildCommit
	}
	c.DBFile = *dbfile
	if *host != "" {
		c.Host = *host
	}
	if err != nil {
		log.Fatal(err)
	}
	log.SetOutput(os.Stdout)

	initializeDB()

	// Run backup if requested
	if *backup {
		log.Println("Running manual database backup...")
		runBackups()
		listBackups()
		return
	}

	cookie := generateCookieKeyIfDNE()
	SessionStore = sessions.NewCookieStore(cookie)
	SessionStore.Options.HttpOnly = true
	SessionStore.Options.SameSite = http.SameSiteLaxMode
	if Debug == "debug" {
		SessionStore.Options.Secure = false
	} else {
		SessionStore.Options.Secure = true
	}
	// load domains in memory
	refreshDomainMap()

	// Start backup service
	startBackupJob()

	wg := new(sync.WaitGroup)
	wg.Add(4)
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
