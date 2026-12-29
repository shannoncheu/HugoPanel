package main

import (
	"crypto/rand"
	"database/sql"
	"log"
	"net/http"
	"time"
)

const sessionLife = 30 * 24 * time.Hour

func initSessions() {
	for _, q := range []string{
		"CREATE TABLE IF NOT EXISTS wish_sessions(token_hash TEXT PRIMARY KEY, csrf TEXT NOT NULL, expires_at INTEGER NOT NULL)",
		"CREATE INDEX IF NOT EXISTS wish_session_expiry ON wish_sessions(expires_at)",
		"CREATE TRIGGER IF NOT EXISTS wish_password_changed AFTER UPDATE OF hash ON admin WHEN OLD.hash IS NOT NEW.hash BEGIN DELETE FROM wish_sessions; END",
		"CREATE TRIGGER IF NOT EXISTS wish_admin_deleted AFTER DELETE ON admin BEGIN DELETE FROM wish_sessions; END",
		"CREATE TRIGGER IF NOT EXISTS wish_admin_created AFTER INSERT ON admin BEGIN DELETE FROM wish_sessions; END",
	} {
		if _, e := db.Exec(q); e != nil {
			log.Fatal(e)
		}
	}
	clean := func() {
		if _, e := db.Exec("DELETE FROM wish_sessions WHERE expires_at<=?", time.Now().Unix()); e != nil {
			log.Print("session cleanup failed")
		}
	}
	clean()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			clean()
		}
	}()
}

func sessionFor(r *http.Request) (string, string, error) {
	c, e := r.Cookie("wish")
	if e != nil || c.Value == "" {
		return "", "", nil
	}
	key := digest([]byte(c.Value))
	var csrf string
	e = db.QueryRow("SELECT csrf FROM wish_sessions WHERE token_hash=? AND expires_at>?", key, time.Now().Unix()).Scan(&csrf)
	if e == sql.ErrNoRows {
		return "", "", nil
	}
	return key, csrf, e
}

func sendSession(w http.ResponseWriter, value string, exp time.Time, age int) {
	http.SetCookie(w, &http.Cookie{Name: "wish", Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: exp, MaxAge: age})
}

func loginSession(w http.ResponseWriter, previous string) (string, error) {
	token, csrf := rand.Text(), rand.Text()
	exp := time.Now().Add(sessionLife)
	tx, e := db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM wish_sessions WHERE token_hash=? OR expires_at<=?", previous, time.Now().Unix()); e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO wish_sessions(token_hash,csrf,expires_at) VALUES(?,?,?)", digest([]byte(token)), csrf, exp.Unix()); e != nil {
		return "", e
	}
	if e = tx.Commit(); e != nil {
		return "", e
	}
	sendSession(w, token, exp, int(sessionLife/time.Second))
	return csrf, nil
}
