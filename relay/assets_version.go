package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Cloudflare tells browsers to keep scripts and styles for hours, whatever this server
// says, so a page asks for museum.js and museum.css by an address that changes with
// their contents: a phone that kept an older copy fetches the new one the moment it changes.
func assetVersion(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])[:10]
}

func versionAssets(page string) string {
	return strings.NewReplacer(
		`<script src="/museum.js">`, `<script src="/museum.js?v=`+assetVersion(museumJS)+`">`,
		`<link rel="stylesheet" href="/museum.css">`, `<link rel="stylesheet" href="/museum.css?v=`+assetVersion(museumCSS)+`">`,
	).Replace(page)
}

func init() {
	for _, page := range []*string{&lobbyHTML, &mapsWingHTML, &modelsHTML, &curatorsHTML, &csMuseumHTML, &demosHTML} {
		*page = versionAssets(*page)
	}
	for _, page := range []*[]byte{&peopleHTML, &telemetryHTML, &catalogueHTML} {
		*page = []byte(versionAssets(string(*page)))
	}
}
