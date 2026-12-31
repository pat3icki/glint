// SPDX-License-Identifier: MIT

// Package tests provides reusable live-testing clients for Glint.
//
// The local infrastructure (PostgreSQL and Anvil) is defined by Dockerfile in
// this package. Go tests run on the host and obtain clients through the
// context-only helpers GetEthClient, GetPostgresClient, GetClients,
// GetTransactor, DeployFixture and ResetDatabase.
//
// Connection details are read from environment variables first, falling back
// to the ENV declarations in Dockerfile. Changing a password or port in
// Dockerfile therefore propagates to every test importing this package.
package tests

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	defaultHost          = "127.0.0.1"
	defaultAnvilPort     = "8545"
	defaultPostgresPort  = "5432"
	defaultAnvilMnemonic = "test test test test test test test test test test test junk"
	defaultAnvilChainID  = 31337
	defaultAnvilAccount  = 0
	defaultAnvilWallets  = 10
)

var (
	dockerEnvOnce sync.Once
	dockerEnv     map[string]string
)

// dockerfileEnv parses the ENV declarations in Dockerfile so that credentials
// and ports have a single source of truth for the container and host tests.
func dockerfileEnv() map[string]string {
	dockerEnvOnce.Do(func() {
		dockerEnv = make(map[string]string)
		_, file, _, ok := runtime.Caller(0)
		if !ok {
			return
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(file), "Dockerfile"))
		if err != nil {
			return
		}
		var block string
		flush := func() {
			if block == "" {
				return
			}
			body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(block), "ENV"))
			for _, field := range envFields(body) {
				k, v, found := strings.Cut(field, "=")
				if !found {
					continue
				}
				dockerEnv[k] = strings.Trim(v, `"'`)
			}
			block = ""
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(strings.ToUpper(line), "ENV ") || block == "" && strings.EqualFold(line, "ENV") {
				block = line
			} else if block != "" {
				block += " " + line
			} else {
				continue
			}
			if !strings.HasSuffix(block, `\`) {
				flush()
			} else {
				block = strings.TrimSuffix(block, `\`)
			}
		}
		flush()
	})
	return dockerEnv
}

// envFields splits a Dockerfile ENV instruction into KEY=VALUE fields while
// keeping quoted values (such as the Anvil mnemonic) intact.
func envFields(s string) []string {
	var fields []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ' ' || c == '\t':
			if cur.Len() > 0 {
				fields = append(fields, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		fields = append(fields, cur.String())
	}
	return fields
}

// setting resolves key from the host environment, then from Dockerfile ENV.
func setting(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return dockerfileEnv()[key]
}

func rpcURL() string {
	if v := setting("GLINT_RPC_URL"); v != "" {
		return v
	}
	return "http://" + defaultHost + ":" + settingOr("ANVIL_PORT", defaultAnvilPort)
}

// PostgresDSN returns the live PostgreSQL connection string used by the
// exported client helpers, resolved from host env or Dockerfile ENV.
func PostgresDSN() string { return postgresDSN() }

func postgresDSN() string {
	if v := os.Getenv("GLINT_LIVE_DATABASE_URL"); v != "" {
		return v
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(settingOr("POSTGRES_USER", "glint"), settingOr("POSTGRES_PASSWORD", "glint")),
		Host:   defaultHost + ":" + settingOr("POSTGRES_PORT", defaultPostgresPort),
		Path:   "/" + settingOr("POSTGRES_DB", "glint_live"),
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func chainID() uint64 {
	v, err := strconv.ParseUint(settingOr("ANVIL_CHAIN_ID", strconv.Itoa(defaultAnvilChainID)), 10, 64)
	if err != nil {
		return defaultAnvilChainID
	}
	return v
}

func mnemonic() string {
	return settingOr("ANVIL_MNEMONIC", defaultAnvilMnemonic)
}

func accountIndex() int {
	v, err := strconv.Atoi(settingOr("ANVIL_ACCOUNT_INDEX", strconv.Itoa(defaultAnvilAccount)))
	if err != nil || v < 0 {
		return defaultAnvilAccount
	}
	return v
}

func walletCount() int {
	v, err := strconv.Atoi(settingOr("ANVIL_WALLETS", strconv.Itoa(defaultAnvilWallets)))
	if err != nil || v <= 0 {
		return defaultAnvilWallets
	}
	return v
}

func network() string {
	return fmt.Sprintf("anvil-%d", chainID())
}

func settingOr(key, fallback string) string {
	if v := setting(key); v != "" {
		return v
	}
	return fallback
}
