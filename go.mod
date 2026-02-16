module github.com/alexwennerberg/flounder

go 1.23.0

toolchain go1.23.8

require (
	git.sr.ht/~adnano/go-gemini v0.2.6
	git.sr.ht/~aw/gmi2html v0.1.5
	git.sr.ht/~aw/gorilla-feeds v1.1.4
	github.com/alexwennerberg/rrdmetrics v0.0.0
	github.com/go-chi/chi/v5 v5.2.3
	github.com/go-chi/hostrouter v0.3.0
	github.com/go-chi/httplog/v2 v2.1.1
	github.com/gorilla/sessions v1.4.0
	github.com/mattn/go-sqlite3 v1.14.32
	github.com/mitchellh/go-finger v0.0.0-20170709001451-be12f0ff8b97
	github.com/pkg/sftp v1.13.9
	golang.org/x/crypto v0.41.0
	golang.org/x/time v0.12.0
)

require (
	github.com/alexwennerberg/rrd v0.0.0-20250523034431-0a0c1035d1b7 // indirect
	github.com/gorilla/securecookie v1.1.2 // indirect
	github.com/kr/fs v0.1.0 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/rogpeppe/go-internal v1.10.0 // indirect
	github.com/stretchr/testify v1.10.0 // indirect
	golang.org/x/net v0.43.0 // indirect
	golang.org/x/sys v0.35.0 // indirect
	golang.org/x/text v0.28.0 // indirect
)

replace git.sr.ht/~aw/gmi2html v0.1.5 => ./gmi2html

replace github.com/alexwennerberg/rrdmetrics v0.0.0 => ../rrdmetrics
