# FBX prototype

Use Go, standard-library flag handling and testing, and yaml/v4 for configuration. Use `golang.org/x/crypto/bcrypt` for guest password hashing. Keep command routing in main.go, flag parsing in cmd/, and reusable code under pkg/. Follow Effective Go and the Go Proverbs.

Keep installer and manager responsibilities separate from the calling user's image preparation and provisioning. Authenticate management clients using Unix peer credentials. Never feed user-supplied executable files into the jailer as host programs. All host VM launches must go through the jailer and use the Firecracker Unix API. Preserve the separation between a named shared subnet and individual VM TAP interfaces.

Run go test ./... and go vet ./... before packaging. Use an opt-in Linux KVM host for live integration tests.
