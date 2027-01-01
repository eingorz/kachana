package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eingorz/kachana/internal/store"
)

const (
	maxReason      = 200
	reportsPerHour = 20
	reportsShown   = 50 // posts at once, the next ones come up as these are handled
	logPerPage     = 50
)

// section is a tab of the administration. Key is also the name of its template
// and the start of its texts.
type section struct {
	Key, Href string
	level     level
}

var sections = []section{
	{"overview", "/mod", mod}, {"stats", "/mod/stats", mod}, {"reports", "/mod/reports", mod}, {"users", "/mod/users", mod}, {"invites", "/mod/invites", mod},
	{"boards", "/admin/boards", admin}, {"reactions", "/admin/reactions", admin}, {"instance", "/admin/instance", admin}, {"log", "/admin/log", admin},
}

// Sections are the tabs the viewer may open.
func (q *request) Sections() []section {
	var out []section
	for _, s := range sections {
		if s.level == mod && q.user.IsMod() || q.user.IsAdmin() {
			out = append(out, s)
		}
	}
	return out
}

// Section is the tab a page belongs to.
func (p page) Section() string {
	s, _, _ := strings.Cut(p.Name, "-")
	return s
}

// Overview

// serverInfo is about the machine and only for admins.
type serverInfo struct {
	Size, Free   int64 // -1 = unknown
	Release      string
	Backup       time.Time // zero = none in the data directory
	BackupSize   int64
	BackupFailed bool
}

func (s *Server) overview(q *request) error {
	d := struct {
		store.Totals
		Server *serverInfo
	}{}
	var err error
	if d.Totals, err = s.store.Totals(q.Context()); err != nil {
		return err
	}
	if q.user.IsAdmin() {
		in := &serverInfo{Release: s.Release}
		if in.Size, err = s.store.Size(); err != nil {
			s.log.Printf("size of data: %v", err)
			in.Size = -1
		}
		if in.Free, err = s.store.Free(); err != nil {
			s.log.Printf("free space: %v", err)
			in.Free = -1
		}
		in.BackupFailed = true
		if s.LastBackup != nil {
			if in.Backup, in.BackupSize, err = s.LastBackup(); err != nil {
				s.log.Printf("last backup: %v", err)
			}
			in.BackupFailed = err != nil
		}
		d.Server = in
	}
	return q.render(http.StatusOK, "overview", q.T("overview.title"), d)
}

// Reports

type reportForm struct {
	Post   postView
	Reason string
}

func (s *Server) reportPage(q *request) error { return q.showReport(http.StatusOK, "", nil) }

func (q *request) showReport(status int, reason string, formErr error) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	v, err := q.postView(id)
	if err != nil {
		return err
	}
	if v.Deleted {
		return errNotFound
	}
	v.CanDelete, v.CanReport = false, false
	return q.renderErr(status, "report", q.T("report.title"), reportForm{v, reason}, formErr)
}

// report treats every post the same, also one's own: a difference could tell
// somebody who wrote it.
func (s *Server) report(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	reason := strings.Join(strings.Fields(q.PostFormValue("reason")), " ")
	if reason == "" {
		return q.showReport(http.StatusUnprocessableEntity, "", invalid("error.report_reason"))
	}
	if utf8.RuneCountInString(reason) > maxReason {
		return q.showReport(http.StatusUnprocessableEntity, reason, invalid("error.too_long", maxReason))
	}
	if !s.reporting.Take(strconv.FormatInt(q.user.ID, 10), reportsPerHour) {
		return q.showReport(http.StatusTooManyRequests, reason, invalid("error.report_limit"))
	}
	err = s.store.Report(q.Context(), id, q.user.ID, reason)
	if errors.Is(err, store.ErrReported) {
		return q.showReport(http.StatusUnprocessableEntity, "", invalid("error.reported"))
	}
	if err != nil {
		return err
	}
	p, err := s.store.Post(q.Context(), id)
	if err != nil {
		return err
	}
	return q.redirect("/t/" + strconv.FormatInt(p.ThreadID, 10) + "?ok=reported#p" + strconv.FormatInt(id, 10))
}

// reportView is all a template learns about a report. Reporter is filled in
// only when an admin is looking.
type reportView struct {
	Reporter  string
	Reason    string
	CreatedAt time.Time
}

func viewReport(viewer *store.User, r store.Report) reportView {
	v := reportView{Reason: r.Reason, CreatedAt: r.CreatedAt}
	if viewer.IsAdmin() {
		v.Reporter = r.Reporter
	}
	return v
}

type reportedView struct {
	Post    postView
	Board   string
	Subject string
	Reports []reportView
	Last    int64 // closing does not touch reports that came later
}

func (s *Server) reports(q *request) error {
	list, err := s.store.Reported(q.Context(), reportsShown)
	if err != nil {
		return err
	}
	posts := make([]store.Post, len(list))
	for i, r := range list {
		posts[i] = r.Post
	}
	views, err := q.viewPosts(0, posts...)
	if err != nil {
		return err
	}
	out := make([]reportedView, len(list))
	for i, r := range list {
		// The page has buttons of its own.
		views[i].CanDelete, views[i].CanReport = false, false
		out[i] = reportedView{Post: views[i], Board: r.Board, Subject: r.Subject}
		for _, one := range r.Reports {
			out[i].Reports = append(out[i].Reports, viewReport(q.user, one))
			out[i].Last = one.ID
		}
	}
	return q.render(http.StatusOK, "reports", q.T("reports.title"), out)
}

func (s *Server) closeReports(q *request) error {
	id, err := q.id("id")
	if err != nil {
		return err
	}
	last, err := strconv.ParseInt(q.PostFormValue("last"), 10, 64)
	if err != nil {
		return errBadInput
	}
	if err := s.store.CloseReports(q.Context(), id, last); err != nil {
		return err
	}
	return q.redirect("/mod/reports?ok=closed")
}

// after is where a deletion leads: back to the reports when it started there.
func (q *request) after(to string) error {
	if q.user.IsMod() && q.PostFormValue("from") == "reports" {
		to = "/mod/reports"
	}
	return q.redirect(to + "?ok=deleted")
}

// Log

// Detail completes an entry in the language of the viewer.
func (p page) Detail(e store.LogEntry) string {
	var out []string
	until := ""
	if !e.Until.IsZero() {
		until = p.T("invites.until") + " " + p.Date(e.Until)
	}
	switch e.Action {
	case store.ActBan:
		if until = p.T("users.banned_forever"); !e.Until.IsZero() {
			until = p.T("users.banned_until") + " " + p.Date(e.Until)
		}
		out = append(out, until, e.Note)
	case store.ActInviteNew:
		uses := e.Note
		if uses == "0" {
			uses = p.T("invites.unlimited")
		}
		if until == "" {
			until = p.T("invites.validity") + ": " + p.T("invites.no_expiry")
		}
		out = append(out, p.T("invites.uses")+": "+uses, until)
	case store.ActReactionImport:
		added, replaced, _ := strings.Cut(e.Note, " ")
		out = append(out, p.T("pack.logged", added, replaced))
	case store.ActInstanceEdit:
		for _, field := range strings.Fields(e.Note) {
			out = append(out, p.T("instance."+field))
		}
	default:
		out = append(out, e.Note)
	}
	var full []string
	for _, s := range out {
		if s != "" {
			full = append(full, s)
		}
	}
	return strings.Join(full, ", ")
}

func (s *Server) moderationLog(q *request) error {
	n := pageNumber(q)
	list, err := s.store.Log(q.Context(), logPerPage+1, (n-1)*logPerPage)
	if err != nil {
		return err
	}
	d := struct {
		List       []store.LogEntry
		Prev, Next int
	}{Prev: n - 1}
	if len(list) > logPerPage {
		list, d.Next = list[:logPerPage], n+1
	}
	d.List = list
	return q.render(http.StatusOK, "log", q.T("log.title"), d)
}
