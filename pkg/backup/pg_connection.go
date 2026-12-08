package backup

import (
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"unicode"
)

// PostgreSQL client tools receive connection values through their documented
// environment variables, including the exact TLS mode and certificate paths.
// Reject unrepresentable parameters rather than weakening connection policy.
func postgresConnectionEnvironment(raw string) ([]string, error) {
	settings := map[string]string{}
	if strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://") {
		uri, err := url.Parse(raw)
		if err != nil {
			return nil, errors.New("invalid PostgreSQL backup connection")
		}
		if uri.User != nil {
			settings["user"] = uri.User.Username()
			if password, present := uri.User.Password(); present {
				settings["password"] = password
			}
		}
		var hosts, ports []string
		for _, host := range strings.Split(uri.Host, ",") {
			if host == "" {
				continue
			}
			name, port, err := net.SplitHostPort(host)
			if err != nil {
				if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
					return nil, errors.New("invalid PostgreSQL backup host")
				}
				name, port = strings.Trim(host, "[]"), ""
			}
			hosts, ports = append(hosts, name), append(ports, port)
		}
		if len(hosts) > 0 {
			settings["host"], settings["port"] = strings.Join(hosts, ","), strings.Join(ports, ",")
		}
		if uri.Path != "" {
			settings["dbname"] = strings.TrimPrefix(uri.Path, "/")
		}
		query, err := url.ParseQuery(uri.RawQuery)
		if err != nil {
			return nil, errors.New("invalid PostgreSQL backup query")
		}
		for key, values := range query {
			if len(values) != 1 {
				return nil, errors.New("duplicate PostgreSQL backup connection parameter")
			}
			settings[key] = values[0]
		}
	} else {
		for len(strings.TrimSpace(raw)) > 0 {
			raw = strings.TrimLeftFunc(raw, unicode.IsSpace)
			index := strings.IndexByte(raw, '=')
			if index < 1 {
				return nil, errors.New("invalid PostgreSQL backup connection")
			}
			key := strings.TrimSpace(raw[:index])
			raw = strings.TrimLeftFunc(raw[index+1:], unicode.IsSpace)
			quoted := strings.HasPrefix(raw, "'")
			if quoted {
				raw = raw[1:]
			}
			var value strings.Builder
			closed := !quoted
			for len(raw) > 0 {
				ch := raw[0]
				raw = raw[1:]
				if ch == '\\' {
					if raw == "" {
						return nil, errors.New("invalid PostgreSQL backup escape")
					}
					value.WriteByte(raw[0])
					raw = raw[1:]
					continue
				}
				if quoted && ch == '\'' {
					closed = true
					break
				}
				if !quoted && unicode.IsSpace(rune(ch)) {
					break
				}
				value.WriteByte(ch)
			}
			if !closed || (quoted && raw != "" && !unicode.IsSpace(rune(raw[0]))) {
				return nil, errors.New("invalid PostgreSQL backup quoted value")
			}
			settings[key] = value.String()
		}
	}
	variables := map[string]string{
		"host": "PGHOST", "hostaddr": "PGHOSTADDR", "port": "PGPORT", "dbname": "PGDATABASE", "user": "PGUSER", "password": "PGPASSWORD", "passfile": "PGPASSFILE", "service": "PGSERVICE", "servicefile": "PGSERVICEFILE",
		"sslmode": "PGSSLMODE", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY", "sslrootcert": "PGSSLROOTCERT", "sslcrl": "PGSSLCRL", "sslcrldir": "PGSSLCRLDIR", "sslsni": "PGSSLSNI", "ssl_min_protocol_version": "PGSSLMINPROTOCOLVERSION", "ssl_max_protocol_version": "PGSSLMAXPROTOCOLVERSION", "sslcompression": "PGSSLCOMPRESSION", "sslcertmode": "PGSSLCERTMODE",
		"channel_binding": "PGCHANNELBINDING", "connect_timeout": "PGCONNECT_TIMEOUT", "options": "PGOPTIONS", "application_name": "PGAPPNAME", "target_session_attrs": "PGTARGETSESSIONATTRS", "requirepeer": "PGREQUIREPEER", "gssencmode": "PGGSSENCMODE", "krbsrvname": "PGKRBSRVNAME", "gsslib": "PGGSSLIB", "client_encoding": "PGCLIENTENCODING", "load_balance_hosts": "PGLOADBALANCEHOSTS",
	}
	keys := make([]string, 0, len(settings))
	for key := range settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	environment := make([]string, 0, len(settings))
	for _, key := range keys {
		variable, ok := variables[key]
		if !ok {
			return nil, errors.New("PostgreSQL backup connection contains an unsupported client parameter")
		}
		if strings.ContainsRune(settings[key], 0) {
			return nil, errors.New("invalid PostgreSQL backup connection value")
		}
		environment = append(environment, variable+"="+settings[key])
	}
	return environment, nil
}
