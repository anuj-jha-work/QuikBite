package main

import (
	"bufio"
	"os"
	"strings"
)

// Local convenience only: cloud providers inject environment variables directly.
// Never print the values, and never overwrite explicitly provided configuration.
func loadLocalEnv() {
	f, err := os.Open(".env")
	if err != nil {
		return
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "DATABASE_URL" && key != "DATABASE_TEST_URL" && key != "PORT" && key != "GOOGLE_CLIENT_ID" && key != "GOOGLE_CLIENT_SECRET" && key != "QUICKBITE_BASE_URL" && key != "QUICKBITE_ADMIN_EMAILS" {
			continue
		}
		if _, set := os.LookupEnv(key); set {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) > 1 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		if value != "" {
			_ = os.Setenv(key, value)
		}
	}
}
