// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// The Go site of the test with real Docker, see ../lab.sh. It is a module of its
// own, so that Keelstead itself has none of these drivers.
package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/lib/pq"
)

var version string // Set while it is built.

func write(name string) string {
	if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
		return err.(*fs.PathError).Err.Error()
	}
	return "yes"
}
func read(name string) string { data, _ := os.ReadFile(name); return strings.TrimSpace(string(data)) }

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// open tries every driver that knows the address, as it is.
func open() (db *sql.DB, users []string) {
	at := os.Getenv("DATABASE_URL")
	name, question := "postgres", "SELECT current_user"
	if os.Getenv("DB_CONNECTION") == "mysql" {
		name, question = "mysql", "SELECT substring_index(current_user(), '@', 1)"
	} else {
		pool, err := pgxpool.New(context.Background(), at)
		check(err)
		var user string
		check(pool.QueryRow(context.Background(), question).Scan(&user))
		pool.Close()
		users = append(users, user)
	}
	db, err := sql.Open(name, at)
	check(err)
	var user string
	check(db.QueryRow(question).Scan(&user))
	return db, append(users, user)
}

var held [][]byte

func main() {
	word := ""
	if len(os.Args) > 1 {
		word = os.Args[1]
	}
	switch word {
	case "migrate":
		db, _ := open()
		_, err := db.Exec("CREATE TABLE IF NOT EXISTS made(id int)")
		check(err)
		if os.Getenv("DB_CONNECTION") != "mysql" {
			_, err = db.Exec("GRANT SELECT ON made TO PUBLIC")
			check(err)
		}
		return
	case "worker":
		for ; ; time.Sleep(100 * time.Millisecond) {
			check(os.WriteFile("data/worker", []byte(version), 0o600))
		}
	case "job":
		db, _ := open()
		var n int
		check(db.QueryRow("SELECT count(*) FROM made").Scan(&n))
		check(os.WriteFile("data/job", []byte(version), 0o600))
		return
	case "connect":
		_, users := open()
		fmt.Println(strings.Join(users, " "))
		return
	}
	db, users := open()
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		var n int
		_, zone := time.LoadLocation("Africa/Accra")
		roots, _ := x509.SystemCertPool()
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "go": runtime.Version(), "users": users, "made": db.QueryRow("SELECT count(*) FROM made").Scan(&n) == nil,
			"first": read("/proc/1/comm"), "uid": os.Getuid(), "code": write("/app/api"), "kept": write("/app/data/x"), "worker": read("/app/data/worker"), "job": read("/app/data/job"),
			"limit": debug.SetMemoryLimit(-1) >> 20, "zone": zone == nil, "roots": roots != nil && !roots.Equal(x509.NewCertPool()), "port": os.Getenv("PORT"), "args": os.Args[1:]})
	})
	// Twenty times the memory of the site, but never much of it at once.
	http.HandleFunc("/churn", func(w http.ResponseWriter, _ *http.Request) {
		var keep [8][]byte
		for i := range 20 * 16 {
			keep[i%len(keep)] = make([]byte, 16<<20)
			for j := 0; j < 16<<20; j += 4096 {
				keep[i%len(keep)][j] = 1
			}
		}
		fmt.Fprint(w, "done ", len(keep))
	})
	http.HandleFunc("/hold", func(http.ResponseWriter, *http.Request) {
		for range math.MaxInt {
			b := make([]byte, 16<<20)
			for j := range b {
				b[j] = 1
			}
			held = append(held, b)
		}
	})
	fmt.Println("listening\n" + os.Getenv("DATABASE_URL"))
	check(http.ListenAndServe(os.Getenv("HOST")+":"+os.Getenv("PORT"), nil))
}
