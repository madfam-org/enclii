package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// The silent sign-in callback answers with a page whose one script posts the
// result to the window that opened it. The result is a single JSON object:
// encoding/json escapes quotes, <, >, & and the line separators, so no value
// can end a string or the script element.
//
// The page posts to its own origin only, so that is also the only place that may
// frame it, and its policy runs the one script that carries the answer's nonce.
const (
	silentAuthPageStart = `<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>Silent Auth</title></head>
<body>
<script nonce="`
	silentAuthPageScript = `">
window.parent.postMessage(`
	silentAuthPageEnd = `, window.location.origin);
</script>
</body>
</html>`
)

// writeSilentAuthError reports why there is no session.
func writeSilentAuthError(c *gin.Context, code, description string) {
	writeSilentAuthResult(c, false, gin.H{"error": code, "error_description": description})
}

// writeSilentAuthResult sends the page that posts fields to the parent window.
func writeSilentAuthResult(c *gin.Context, success bool, fields gin.H) {
	fields["type"] = "silent-auth-result"
	fields["success"] = success
	message, err := json.Marshal(fields)
	if err != nil {
		logrus.WithError(err).Error("Failed to encode the silent auth result")
		c.Status(http.StatusInternalServerError)
		return
	}
	nonce := rand.Text()
	c.Header("Content-Security-Policy",
		"default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	c.Header("X-Frame-Options", "SAMEORIGIN")
	// The page can carry session tokens, so nothing may keep a copy of it.
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8",
		[]byte(silentAuthPageStart+nonce+silentAuthPageScript+string(message)+silentAuthPageEnd))
}
