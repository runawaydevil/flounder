package main

const HiddenFolder = ".hidden"
const GemlogFolder = "gemlog"

// TODO make global
type Config struct {
	BuildCommit string
	DBFile          string

	// Not From TOML
	Host            string
	OkExtensions    []string
	MaxFileBytes    int
	MaxFilesPerUser int
	MaxUserBytes    int64
	CookieStoreKey  string
	EnableSFTP      bool
	HttpPort        int

	GeminiCertStore string

	// TODO remove
	HostKeyPath     string
}

func getConfig() (Config, error) {
	var config Config
	config.Host = "flounder.online"
	// TODO
	config.GeminiCertStore = "/home/flounder/go-flounder/certs"
	config.HttpPort = 8165
	config.EnableSFTP = true
	config.MaxFileBytes = 1000000  // 1MB
	config.MaxUserBytes = 10000000 // 10 MB
	config.MaxFilesPerUser = 1024
	config.OkExtensions = []string{".gmi", ".txt", ".jpg", ".gif", ".png", ".json", ".gemini", ""}
	return config, nil
}
