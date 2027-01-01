package agent

import "time"

// Fix makes reports reproducible in tests.
func (a *Agent) Fix(now time.Time, id string) {
	a.now = func() time.Time { return now }
	a.newID = func() string { return id }
}

var MountExclusions = mountExclusions

var HostIPs = hostIPs

// SetGCEMetadata points the Compute Engine metadata client at a test server.
func SetGCEMetadata(url string) { gceMetadata = url }

var MailboxKey = mailboxKey

// SetGCSUpload points the Cloud Storage upload at a test server.
func SetGCSUpload(url string) { gcsUpload = url }
