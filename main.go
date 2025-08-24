package main

import (
	"flag"
	"time"
	"net/http"
	"math/rand"

	"log"
	"os"
	"sync"

	"github.com/gorilla/sessions"
)

//go:debug http2server=0

var c Config // global var to hold static configuration
var Debug string // debug mode
var StartTime time.Time

var BuildCommit string // version

func init() {
    rand.Seed(time.Now().UnixNano())
}

func main() {
	configPath := flag.String("c", "flounder.toml", "path to config file") // doesnt work atm
	migrate := flag.Bool("migrate", false, "run filesystem to database migration")
	backup := flag.Bool("backup", false, "run database backup and exit")
	flag.Parse()
	StartTime = time.Now()
	var err error
	c, err = getConfig(*configPath)
	if BuildCommit != "" {
		BuildCommit = BuildCommit[:7]
		c.BuildCommit = BuildCommit
	}
	if err != nil {
		log.Fatal(err)
	}
	log.SetOutput(os.Stdout)

	initializeDB()

	// Run migration if requested
	if *migrate {
		migrateCommand()
		return
	}

	// Run backup if requested
	if *backup {
		log.Println("Running manual database backup...")
		runBackups()
		listBackups()
		return
	}

	cookie := generateCookieKeyIfDNE()
	SessionStore = sessions.NewCookieStore(cookie)
	if Debug  == "debug" {
		SessionStore.Options.Secure = false
		SessionStore.Options.SameSite = http.SameSiteLaxMode
	}
	// load domains in memory
	refreshDomainMap()

	// Start backup service
	startBackupJob()

	wg := new(sync.WaitGroup)
	wg.Add(2)
	go func() {
		runHTTPServer()
		wg.Done()
	}()
	go func() {
		runGeminiServer()
		wg.Done()
	}()
	// go func() {
		// runSFTPServer()
		// wg.Done()
	// }()
	go func() {
		runFingerServer()
		wg.Done()
	}()
	wg.Wait()
}
