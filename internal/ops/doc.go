// Package ops looks after a running instance from the outside: backup, restore
// and update. It does not import the rest of Kachana. What it needs to know
// comes in through App and Layout, and the server only has to answer
// HealthHandler on HealthPath.
//
// Contract with the kachana binary and with install.sh:
//
//	kachana --data DIR   runs the server in the foreground, SIGTERM stops it
//	kachana version      prints a line that contains the version
//	kachana backup | verify | restore | update   handled by App.Run
//	GET /healthz         HealthHandler, no login needed; with "tls = auto" it
//	                     must also answer over plain HTTP on port 80
//
// The server keeps its database open in WAL mode for as long as it runs. That
// is how restore and update notice that it was not stopped. It must commit a
// database row only after the uploaded file it names is on disk, and delete a
// file only after the commit that drops the row; then a backup taken under load
// never misses a file.
//
// A release is a directory of plain files behind one URL: VERSION, SHA256SUMS
// (sha256sum format, VERSION included) and kachana-linux-<arch>.
package ops
