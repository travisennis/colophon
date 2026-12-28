package library

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/config"
)

func TestReadingProjectionScaling(t *testing.T) {
	// Before identity and alias indexing, this fixture took about 17.56s;
	// after indexing it takes about 18ms.
	const count = 600
	dir := t.TempDir()
	var history, stopped, ratings, aliases strings.Builder
	history.WriteString("title,author,publication_year,isbn,date_read\n")
	stopped.WriteString("title,author,isbn,date_stopped,reason\n")
	ratings.WriteString("title,author,rating,rated_on\n")
	aliases.WriteString("[")
	for i := 0; i < count; i++ {
		title, author := fmt.Sprintf("History %d", i), fmt.Sprintf("Author %d", i)
		if i == 0 {
			title, author = "Alias Left 0", "Alias Author 0"
		}
		fmt.Fprintf(&history, "%s,%s,,,1/2/2020\n", title, author)
		stoppedTitle := fmt.Sprintf("Stopped %d", i)
		if i == 0 {
			stoppedTitle = "Alias Left 0"
		}
		fmt.Fprintf(&stopped, "%s,%s,,1/3/2020,private\n", stoppedTitle, author)
		ratingTitle := fmt.Sprintf("Rating %d", i)
		if i == 0 {
			ratingTitle = "Alias Left 0"
		}
		fmt.Fprintf(&ratings, "%s,%s,4,1/4/2020\n", ratingTitle, author)
		if i > 0 {
			aliases.WriteByte(',')
		}
		fmt.Fprintf(&aliases, `{"evidence":"Reviewed","reviewed_on":"2026-12-24","left":{"title":"Alias Left %d","author":"Alias Author %d"},"right":{"title":"Alias Right %d","author":"Alias Author %d"}}`, i, i, i, i)
	}
	aliases.WriteString("]")

	historyPath := filepath.Join(dir, "history")
	stoppedPath := filepath.Join(dir, "stopped")
	ratingsPath := filepath.Join(dir, "ratings")
	aliasesPath := filepath.Join(dir, "aliases")
	putFile(t, historyPath, history.String())
	putFile(t, stoppedPath, stopped.String())
	putFile(t, ratingsPath, ratings.String())
	putFile(t, aliasesPath, aliases.String())

	cfg := config.Reading{
		HistoryCSV: historyPath, SetAsideCSV: stoppedPath, RatingsCSV: ratingsPath, AliasesJSON: aliasesPath,
		ExposeReading: "read,set-aside,history,ratings",
	}
	books := make([]entry, count)
	for i := range books {
		title, author := fmt.Sprintf("Book %d", i), fmt.Sprintf("Writer %d", i)
		if i == 0 {
			title, author = "Alias Right 0", "Alias Author 0"
		}
		books[i].pub = Publication{
			ID:       fmt.Sprintf("book-%d", i),
			Filename: fmt.Sprintf("book-%d.epub", i),
			Title:    title,
			Creators: []string{author},
		}
	}

	source := new(readingSource)
	started := time.Now()
	if err := source.refresh(cfg, true); err != nil {
		t.Fatal(err)
	}
	source.apply(&Library{books: books})
	elapsed := time.Since(started)
	t.Logf("reading projection: %d books, events and aliases in %s", count, elapsed)

	reading := books[0].pub.Reading
	if reading == nil || reading.Status != Read || !reading.Stopped || reading.Rating != 4 {
		t.Fatalf("alias-matched reading = %+v", reading)
	}
	if books[1].pub.Reading != nil {
		t.Fatalf("unrelated book reading = %+v", books[1].pub.Reading)
	}
	if elapsed > time.Second {
		t.Fatalf("reading projection took %s; want far below the cubic baseline", elapsed)
	}
}
