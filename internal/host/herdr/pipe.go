package herdr

// PipeName returns the Windows named pipe herdr serves for a socket path,
// e.g. \\.\pipe\C:\Users\me\AppData\Roaming\herdr\herdr.sock.
func PipeName(socketPath string) string { return `\\.\pipe\` + socketPath }
