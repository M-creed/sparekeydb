package core

import "os"

func getenv(k string) string { return os.Getenv(k) }

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o644) }
