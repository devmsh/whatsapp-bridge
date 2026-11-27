// Command media-dedupe keeps one copy of a media file that many messages use.
//
// The same file (for example a PDF forwarded to three chats) used to be saved
// once per message. This tool finds files with the same bytes, keeps the copy
// of the oldest message, points the other messages to it, fills
// messages.media_sha256, and deletes the extra copies. Thumbnails are handled
// the same way. Only files with the same size are hashed.
//
// Run it from the repo root (stored paths look like "store/videos/x.mp4"):
//
//	go run ./cmd/media-dedupe -db store/messages.db -dry-run
//
// -dry-run only reads: it prints what it would do and changes nothing.
// Stop the bridge before a real run.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"

	_ "github.com/mattn/go-sqlite3"

	"whatsapp-bridge-v2/internal/db"
)

func main() {
	dbPath := flag.String("db", "store/messages.db", "path to messages.db")
	root := flag.String("root", ".", "folder the stored media paths are relative to (the repo root)")
	dryRun := flag.Bool("dry-run", false, "only print what would change; change nothing")
	verbose := flag.Bool("v", false, "print every extra copy")
	flag.Parse()

	// A dry-run opens the DB read-only and skips the migrations, so it
	// really changes nothing. A real run uses NewStore, which adds the
	// media_sha256 column if the DB does not have it yet.
	var st *db.Store
	if *dryRun {
		sqlDB, err := sql.Open("sqlite3", "file:"+*dbPath+"?mode=ro&_busy_timeout=5000")
		if err != nil {
			log.Fatalf("open db: %v", err)
		}
		st = &db.Store{DB: sqlDB}
	} else {
		var err error
		st, err = db.NewStore(*dbPath)
		if err != nil {
			log.Fatalf("open db: %v", err)
		}
	}
	defer st.Close()

	res, err := st.DedupeMediaFiles(*root, *dryRun)
	if err != nil {
		log.Fatalf("dedupe: %v", err)
	}

	verb := "removed"
	if *dryRun {
		verb = "would remove"
	}
	if *verbose {
		for _, p := range res.Removed {
			fmt.Println(verb+":", p)
		}
	}
	fmt.Printf("files checked: %d\n", res.FilesChecked)
	fmt.Printf("files hashed (same size as another): %d\n", res.FilesHashed)
	fmt.Printf("groups of same content: %d\n", res.Groups)
	fmt.Printf("extra copies %s: %d\n", verb, res.FilesRemoved)
	fmt.Printf("space freed: %.1f MB\n", float64(res.BytesFreed)/(1024*1024))
	if !*dryRun {
		fmt.Printf("message rows moved to the kept copy: %d\n", res.RowsRepointed)
	}
}
