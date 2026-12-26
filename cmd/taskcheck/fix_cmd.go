package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/Shemistan/taskcheck/internal/feedback"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/store"
)

// fixCommand handles parsed local commands before opening a review session.
// In particular, do not call session.show, which captures the checkout again.
func fixCommand(ctx context.Context, o options, out io.Writer) (int, error) {
	if len(o.args) == 0 || !id.MatchString(o.args[0]) {
		return 2, errors.New("нужен ID запуска")
	}
	switch o.command {
	case "report":
		if o.get("format") != "fix-prompt" || len(o.flags["finding"]) != 1 || len(o.args) != 1 ||
			!o.only("format finding non-interactive out") {
			return 2, errors.New("нужны --format fix-prompt и один --finding")
		}
	case "feedback":
		if !o.only("decision reason assertion non-interactive") || o.has("assertion") && len(o.args) != 1 ||
			!o.has("assertion") && len(o.args) != 2 {
			return 2, errors.New("unsupported: feedback parameters")
		}
	default:
		return 2, errors.New("unsupported: command")
	}
	root, err := store.Dir()
	if err != nil {
		return 4, err
	}
	r, meta, err := report.SavedReview(ctx, root, o.args[0])
	if err != nil {
		return failure(err)
	}
	if o.command == "feedback" {
		in := feedback.Input{Assertion: o.get("assertion"), Decision: o.get("decision"), Reason: o.get("reason")}
		if len(o.args) == 2 {
			in.Finding = o.args[1]
		}
		db, err := store.Open(root, time.Now)
		if err != nil {
			return 4, err
		}
		defer db.Close()
		err = feedback.Save(ctx, db, r, in, "uid:"+strconv.Itoa(os.Getuid()), time.Now, rand.Text)
		if errors.Is(err, feedback.ErrTarget) || errors.Is(err, feedback.ErrDecision) || errors.Is(err, feedback.ErrReason) {
			return 2, err
		}
		if err != nil {
			return failure(err)
		}
		if _, err = fmt.Fprintln(out, "Отзыв сохранён. Исходный отчёт и вердикт не изменены."); err != nil {
			return 4, err
		}
		return 0, nil
	}

	dir, err := os.OpenRoot(root)
	if err != nil {
		return 4, errors.New("artifact_lost: state")
	}
	defer dir.Close()
	md, err := report.FixPrompt(r, o.get("finding"), dir.FS())
	if errors.Is(err, report.ErrFinding) {
		return 2, err
	}
	if err != nil {
		return failure(err)
	}
	if ctx.Err() != nil {
		return 130, ctx.Err()
	}
	if o.has("out") {
		if meta.Project == "" {
			return 4, errors.New("artifact_lost: project")
		}
		f, err := openExport(meta.Project, o.get("out"), true)
		if err != nil {
			return 4, errors.New("--out: нужен новый файл вне рабочей копии")
		}
		_, err = io.WriteString(f, md)
		err = errors.Join(err, f.Close())
	} else {
		_, err = io.WriteString(out, md)
	}
	if err != nil {
		return 4, errors.New("не удалось записать задание")
	}
	return 0, nil
}
