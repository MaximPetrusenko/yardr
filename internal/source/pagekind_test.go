package source

import (
	"strings"
	"testing"
)

func TestPageKindOf(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		html string
		want string
	}{
		{"deck basic", `<!doctype html><html><head><meta name="yardr:kind" content="deck"><title>T</title></head><body></body></html>`, "deck"},
		{"board basic", `<!doctype html><html><head><meta name="yardr:kind" content="board"></head><body></body></html>`, "board"},
		{"no meta", `<!doctype html><html><head><title>Doc</title></head><body><p>hi</p></body></html>`, ""},
		{"unknown kind", `<!doctype html><html><head><meta name="yardr:kind" content="slides"></head><body></body></html>`, ""},
		{"empty content", `<!doctype html><html><head><meta name="yardr:kind" content=""></head><body></body></html>`, ""},
		{"missing content", `<!doctype html><html><head><meta name="yardr:kind"></head><body></body></html>`, ""},
		{"uppercase tag and attrs", `<!DOCTYPE html><HTML><HEAD><META NAME="yardr:kind" CONTENT="deck"></HEAD></HTML>`, "deck"},
		{"uppercase content value not folded", `<head><meta name="yardr:kind" content="DECK"></head>`, ""},
		{"mixed case attrs", `<head><MeTa CoNtEnT='board' NaMe='yardr:kind' /></head>`, "board"},
		{"unquoted attrs", `<head><meta name=yardr:kind content=deck></head>`, "deck"},
		{"spaces around equals", `<head><meta name = "yardr:kind" content = "board"></head>`, "board"},
		{"other metas before", `<head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="yardr:kind" content="deck"></head>`, "deck"},
		{"gt inside earlier attr", `<head><meta name="desc" content="a > b"><meta name="yardr:kind" content="board"></head>`, "board"},
		{"no explicit head tag", `<!doctype html><meta name="yardr:kind" content="deck"><title>T</title><body><h1>Hi</h1></body>`, "deck"},
		{"utf8 bom", "\xef\xbb\xbf<!doctype html><head><meta name=\"yardr:kind\" content=\"deck\"></head>", "deck"},
		{"first kind wins valid then valid", `<head><meta name="yardr:kind" content="deck"><meta name="yardr:kind" content="board"></head>`, "deck"},
		{"first kind wins unknown then valid", `<head><meta name="yardr:kind" content="slides"><meta name="yardr:kind" content="deck"></head>`, ""},
		{"first kind wins missing content then valid", `<head><meta name="yardr:kind"><meta name="yardr:kind" content="deck"></head>`, ""},
		{"duplicate attr first wins", `<head><meta name="yardr:kind" content="deck" content="board"></head>`, "deck"},
		{"duplicate attr first unknown", `<head><meta name="yardr:kind" content="slides" content="deck"></head>`, ""},
		{"after closing head", `<html><head><title>T</title></head><meta name="yardr:kind" content="deck"><body></body></html>`, ""},
		{"after uppercase closing head", `<html><HEAD><title>T</title></HEAD><meta name="yardr:kind" content="deck"></html>`, ""},
		{"in body", `<html><head><title>T</title></head><body><meta name="yardr:kind" content="deck"></body></html>`, ""},
		{"after body without closing head", `<html><head><title>T</title><body><meta name="yardr:kind" content="deck"></body></html>`, ""},
		{"after uppercase body", `<html><head><title>T</title><BODY><meta name="yardr:kind" content="deck"></BODY></html>`, ""},
		{"inside comment", `<head><!-- <meta name="yardr:kind" content="deck"> --></head>`, ""},
		{"after comment containing closing head", `<head><!-- </head><body> --><meta name="yardr:kind" content="deck"></head>`, "deck"},
		{"metadata tag is not meta", `<head><metadata name="yardr:kind" content="deck"></head>`, ""},
		{"unterminated meta at eof", `<head><meta name="yardr:kind" content="deck"`, ""},
		{"just under 64 KiB cap", `<head>` + strings.Repeat(" ", pageKindLimit-60) + `<meta name="yardr:kind" content="deck"></head>`, "deck"},
		{"past 64 KiB cap", `<head>` + strings.Repeat(" ", pageKindLimit) + `<meta name="yardr:kind" content="deck"></head>`, ""},
		{"cut mid-tag by 64 KiB cap", `<head>` + strings.Repeat(" ", pageKindLimit-25) + `<meta name="yardr:kind" content="deck"></head>`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := PageKindOf([]byte(tc.html)); got != tc.want {
				t.Errorf("PageKindOf = %q, want %q", got, tc.want)
			}
		})
	}
}
