//go:build unit

package pgxconn

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarryconfig"
)

// The pool settings' and the provider settings' zeros are the values their
// default tags give them.
func TestDefaults_ZeroSettingsAreTheTagDefaults(t *testing.T) {
	taggedPool := providertest.Defaults[quarryconfig.PoolSettings](t)
	assert.Equal(t, taggedPool, PoolDefaults(quarryconfig.PoolSettings{}))
	assert.Equal(t, taggedPool, PoolDefaults(taggedPool), "a default is not defaulted again")
	taggedProvider := providertest.Defaults[quarryconfig.ProviderConfig](t)
	assert.Equal(t, taggedProvider, ProviderDefaults(quarryconfig.ProviderConfig{}))
	assert.Equal(t, taggedProvider, ProviderDefaults(taggedProvider), "a default is not defaulted again")
	taggedExecution := providertest.Defaults[quarryconfig.ExecutionSettings](t)
	assert.Equal(t, taggedExecution, ExecutionDefaults(quarryconfig.ExecutionSettings{}))
	assert.Equal(t, taggedExecution, ExecutionDefaults(taggedExecution), "a default is not defaulted again")
}

// defaultConnection is the connection of settings left at their defaults.
func defaultConnection() Connection {
	connection := Connection{Execution: ExecutionDefaults(quarryconfig.ExecutionSettings{})}
	return connection
}

// The settings left at their defaults are the pool pgxpool makes of the same
// DSN, but for the limits quarry gives a default of its own.
func TestPoolConfig_DefaultsArePgxsOwn(t *testing.T) {
	const dsn = "postgres://app@db.example.com/app"
	own, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg, err := PoolConfig(dsn, defaultConnection(), PoolDefaults(quarryconfig.PoolSettings{}), "")
	require.NoError(t, err)
	assert.Equal(t, own.MinIdleConns, cfg.MinIdleConns)
	assert.Equal(t, own.PingTimeout, cfg.PingTimeout)
	assert.Equal(t, own.ConnConfig.DefaultQueryExecMode, cfg.ConnConfig.DefaultQueryExecMode)
	assert.Equal(t, own.ConnConfig.StatementCacheCapacity, cfg.ConnConfig.StatementCacheCapacity)
	assert.Equal(t, own.ConnConfig.DescriptionCacheCapacity, cfg.ConnConfig.DescriptionCacheCapacity)
}

// An execution mode's name is the one pgx reads in a DSN.
func TestPoolConfig_ExecutionModes(t *testing.T) {
	for _, name := range []quarryconfig.QueryExecMode{
		quarryconfig.QueryExecModeCacheStatement,
		quarryconfig.QueryExecModeCacheDescribe,
		quarryconfig.QueryExecModeDescribeExec,
		quarryconfig.QueryExecModeExec,
		quarryconfig.QueryExecModeSimpleProtocol,
	} {
		t.Run(string(name), func(t *testing.T) {
			const dsn = "postgres://app@db.example.com/app"
			own, err := pgx.ParseConfig(dsn + "?default_query_exec_mode=" + string(name))
			require.NoError(t, err)
			connection := defaultConnection()
			connection.Execution.DefaultQueryExecMode = name
			cfg, err := PoolConfig(dsn, connection, PoolDefaults(quarryconfig.PoolSettings{}), "")
			require.NoError(t, err)
			assert.Equal(t, own.DefaultQueryExecMode, cfg.ConnConfig.DefaultQueryExecMode)
		})
	}
}

// A connection is pinged once it has been idle for longer than ping_idle_time.
func TestPoolConfig_PingIdleTime(t *testing.T) {
	settings := PoolDefaults(quarryconfig.PoolSettings{PingIdleTime: time.Minute})
	cfg, err := PoolConfig("postgres://app@db.example.com/app", defaultConnection(), settings, "")
	require.NoError(t, err)
	assert.False(t, cfg.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: time.Minute}))
	assert.True(t, cfg.ShouldPing(t.Context(), pgxpool.ShouldPingParams{IdleDuration: time.Minute + time.Nanosecond}))
}

// max_conn_lifetime_jitter spreads the pool's connections' closing by up
// to its value, and a negative one adds none.
func TestPoolConfig_LifetimeJitter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		jitter time.Duration
		want   time.Duration
	}{
		{name: "the default", jitter: 0, want: 5 * time.Minute},
		{name: "a jitter of its own", jitter: time.Minute, want: time.Minute},
		{name: "negative adds none", jitter: -1, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := quarryconfig.PoolSettings{MaxConnLifetimeJitter: tc.jitter}
			settings = PoolDefaults(settings)
			cfg, err := PoolConfig("postgres://app@db.example.com/app", defaultConnection(), settings, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.MaxConnLifetimeJitter)
		})
	}
}

// A DSN key that sets what a setting holds is refused naming that setting, a
// reader's pool settings under its prefix and the settings both pools share
// without it, and so is a pool parameter pgx does not know.
func TestPoolConfig_RefusesAKeyASettingHolds(t *testing.T) {
	for _, tc := range []struct{ key, value, want string }{
		{"pool_max_conns", "50", "set it with the reader.max_conns setting"},
		{"pool_min_conns", "2", "set it with the reader.min_conns setting"},
		{"pool_min_idle_conns", "2", "set it with the reader.min_idle_conns setting"},
		{"pool_max_conn_lifetime", "1m", "set it with the reader.max_conn_lifetime setting"},
		{"pool_max_conn_lifetime_jitter", "1m", "set it with the reader.max_conn_lifetime_jitter setting"},
		{"pool_max_conn_idle_time", "1m", "set it with the reader.max_conn_idle_time setting"},
		{"pool_health_check_period", "1m", "set it with the reader.health_check_period setting"},
		{"pool_ping_timeout", "1s", "set it with the reader.ping_timeout setting"},
		{"pool_size", "50", "a pool parameter pgx does not know"},
		{"connect_timeout", "3", "set it with the reader.connect_timeout setting, not in the DSN, its service file or PGCONNECT_TIMEOUT"},
		{"default_query_exec_mode", "exec", "set it with the default_query_exec_mode setting"},
		{"statement_cache_capacity", "64", "set it with the statement_cache_capacity setting"},
		{"description_cache_capacity", "64", "set it with the description_cache_capacity setting"},
	} {
		for form, dsn := range map[string]string{
			"a URL":                  "postgres://app@db.example.com/app?" + tc.key + "=" + tc.value,
			"a keyword/value string": "host=db.example.com user=app dbname=app " + tc.key + "=" + tc.value,
		} {
			t.Run(tc.key+" in "+form, func(t *testing.T) {
				_, err := PoolConfig(dsn, defaultConnection(), PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
				require.EqualError(t, err, "reader.dsn: "+tc.key+": "+tc.want)
			})
		}
	}
}

// A DSN's session parameters, the server-side bounds among them, reach the
// connection configuration the pool opens every connection with, so each
// connection's startup sets them on the server.
func TestPoolConfig_PassesSessionParametersToEveryConnection(t *testing.T) {
	want := map[string]string{
		"statement_timeout":                   "6s",
		"idle_in_transaction_session_timeout": "6s",
		"client_connection_check_interval":    "2s",
	}
	tests := []struct {
		name string
		dsn  string
	}{
		{"a URL", "postgres://app@db.example.com/app?statement_timeout=6s&idle_in_transaction_session_timeout=6s&client_connection_check_interval=2s"},
		{"a keyword/value string", "host=db.example.com user=app dbname=app statement_timeout=6s idle_in_transaction_session_timeout=6s client_connection_check_interval=2s"},
	}
	settings := PoolDefaults(quarryconfig.PoolSettings{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := PoolConfig(tt.dsn, defaultConnection(), settings, "")
			require.NoError(t, err)
			for param, value := range want {
				assert.Equal(t, value, cfg.ConnConfig.RuntimeParams[param], param)
			}
		})
	}
}

// A session timeout reaches the startup of every connection in milliseconds
// beside the DSN's other parameters, and one that is not set sends nothing: a
// DSN that sets it alone keeps its value. One set in both places is refused,
// whichever way the DSN spells it.
func TestPoolConfig_SessionTimeouts(t *testing.T) {
	const statement, idle = "statement_timeout", "idle_in_transaction_session_timeout"
	const lock, transaction = "lock_timeout", "transaction_timeout"
	lockAndTransaction := quarryconfig.ProviderConfig{LockTimeout: 2 * time.Second, TransactionTimeout: 30 * time.Second}
	both := quarryconfig.ProviderConfig{StatementTimeout: 6 * time.Second, IdleInTransactionSessionTimeout: 1500 * time.Millisecond}
	statementAlone := quarryconfig.ProviderConfig{StatementTimeout: 6 * time.Second}
	refused := "reader.dsn: statement_timeout: the statement_timeout setting sets it too; set it in one of them"
	for _, tc := range []struct {
		name     string
		provider quarryconfig.ProviderConfig
		query    url.Values
		want     map[string]string
		wantErr  string
	}{
		{name: "neither set", want: map[string]string{}},
		{name: "both set", provider: both, want: map[string]string{statement: "6000", idle: "1500"}},
		{name: "the lock's and the transaction's", provider: lockAndTransaction, want: map[string]string{lock: "2000", transaction: "30000"}},
		{name: "the DSN sets the lock's too", provider: lockAndTransaction, query: url.Values{lock: {"1s"}}, wantErr: "reader.dsn: lock_timeout: the lock_timeout setting sets it too; set it in one of them"},
		{name: "the DSN's alone", query: url.Values{statement: {"7s"}}, want: map[string]string{statement: "7s"}},
		{name: "one in each", provider: statementAlone, query: url.Values{idle: {"7s"}}, want: map[string]string{statement: "6000", idle: "7s"}},
		{name: "another parameter among the options", provider: statementAlone, query: url.Values{"options": {"-c lock_timeout=1s --search_path=app"}}, want: map[string]string{statement: "6000", "options": "-c lock_timeout=1s --search_path=app"}},
		{name: "the DSN sets it too", provider: both, query: url.Values{statement: {"7s"}}, wantErr: refused},
		{name: "in another case", provider: both, query: url.Values{"Statement_Timeout": {"7s"}}, wantErr: refused},
		{name: "among the options", provider: both, query: url.Values{"options": {"-c lock_timeout=1s -c statement_timeout=7s"}}, wantErr: refused},
		{name: "among the options in one word", provider: both, query: url.Values{"options": {"-cstatement_timeout=7s"}}, wantErr: refused},
		{name: "as a long option", provider: both, query: url.Values{"options": {"--statement-timeout=7s"}}, wantErr: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A plus sign in a DSN is one, not a space.
			query := strings.ReplaceAll(tc.query.Encode(), "+", "%20")
			dsn := "postgres://app@db.example.com/app?" + query
			connection := defaultConnection()
			connection.Provider = tc.provider
			cfg, err := PoolConfig(dsn, connection, PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.ConnConfig.RuntimeParams)
		})
	}
}

// hookedPool is the pool configuration for dsn with hooks and every setting at
// its default.
func hookedPool(t *testing.T, dsn string, hooks Hooks) *pgxpool.Config {
	t.Helper()
	connection := defaultConnection()
	connection.Hooks = hooks
	cfg, err := PoolConfig(dsn, connection, PoolDefaults(quarryconfig.PoolSettings{}), "")
	require.NoError(t, err)
	return cfg
}

// Under TLSConfig every host over TCP is reached by TLS alone, each verified
// under its own name unless the configuration names one, whatever sslmode the
// DSN has, and a socket is left as it is.
func TestHooks_TLSConfigReachesEveryHostByTLS(t *testing.T) {
	type attempt struct {
		host, serverName string
		protocols        []string
	}
	named := []attempt{{host: "a.example.com", serverName: "a.example.com"}, {host: "b.example.com", serverName: "b.example.com"}}
	for _, tc := range []struct {
		name, dsn string
		config    *tls.Config
		want      []attempt
	}{
		{"no sslmode", "postgres://app@a.example.com,b.example.com/app", &tls.Config{}, named},
		{"allow", "postgres://app@a.example.com,b.example.com/app?sslmode=allow", &tls.Config{}, named},
		{"require", "postgres://app@a.example.com,b.example.com/app?sslmode=require", &tls.Config{}, named},
		{"verify-full", "postgres://app@a.example.com,b.example.com/app?sslmode=verify-full", &tls.Config{}, named},
		{"a server name", "postgres://app@a.example.com/app", &tls.Config{ServerName: "db.internal"}, []attempt{{host: "a.example.com", serverName: "db.internal"}}},
		{"direct negotiation", "postgres://app@a.example.com/app?sslmode=require&sslnegotiation=direct", &tls.Config{}, []attempt{{host: "a.example.com", serverName: "a.example.com", protocols: []string{"postgresql"}}}},
		{"a socket", "host=/var/run/postgresql,a.example.com user=app dbname=app", &tls.Config{}, []attempt{{host: "/var/run/postgresql"}, {host: "a.example.com", serverName: "a.example.com"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roots := x509.NewCertPool()
			tc.config.RootCAs = roots
			conn := hookedPool(t, tc.dsn, Hooks{TLS: tc.config}).ConnConfig
			attempts := []*pgconn.FallbackConfig{{Host: conn.Host, Port: conn.Port, TLSConfig: conn.TLSConfig}}
			attempts = append(attempts, conn.Fallbacks...)
			got := []attempt{}
			for _, made := range attempts {
				if made.TLSConfig == nil {
					got = append(got, attempt{host: made.Host})
					continue
				}
				assert.Same(t, roots, made.TLSConfig.RootCAs)
				assert.False(t, made.TLSConfig.InsecureSkipVerify, "the certificate is verified")
				got = append(got, attempt{host: made.Host, serverName: made.TLSConfig.ServerName, protocols: made.TLSConfig.NextProtos})
			}
			assert.Equal(t, tc.want, got)
			assert.Empty(t, tc.config.NextProtos, "the application's configuration is its own")
		})
	}
}

// tlsServer answers PostgreSQL's request for TLS on a listener of its own, as
// the host its certificate names, example.com, and sends what each handshake
// came to.
func tlsServer(t *testing.T) (address string, certificate *x509.Certificate, handshakes <-chan error) {
	t.Helper()
	issued := httptest.NewTLSServer(nil)
	issued.Close()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	results := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			results <- acceptErr
			return
		}
		defer func() { _ = conn.Close() }()
		request := make([]byte, 8)
		_, readErr := io.ReadFull(conn, request)
		if readErr != nil {
			results <- readErr
			return
		}
		_, writeErr := conn.Write([]byte("S"))
		if writeErr != nil {
			results <- writeErr
			return
		}
		results <- tls.Server(conn, &tls.Config{Certificates: issued.TLS.Certificates}).HandshakeContext(t.Context())
	}()
	address = listener.Addr().String()
	certificate = issued.Certificate()
	return address, certificate, results
}

// A connection is dialled and resolved by the application's functions, and its
// server's certificate verified under the application's roots: one they do not
// hold is refused.
func TestHooks_DialsResolvesAndVerifiesAsTheApplicationHasIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trusted bool
	}{
		{"a certificate its roots hold", true},
		{"a certificate its roots do not", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			address, certificate, handshakes := tlsServer(t)
			roots := x509.NewCertPool()
			if tc.trusted {
				roots.AddCert(certificate)
			}
			var resolved, dialled string
			cfg := hookedPool(t, "postgres://app@example.com:5432/app", Hooks{
				TLS: &tls.Config{RootCAs: roots},
				Lookup: func(_ context.Context, host string) ([]string, error) {
					resolved = host
					addresses := []string{host}
					return addresses, nil
				},
				Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					dialled = addr
					conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
					return conn, err
				},
			})
			_, err := pgx.ConnectConfig(t.Context(), cfg.ConnConfig)
			require.Error(t, err, "the server only shakes hands")
			assert.Equal(t, "example.com", resolved)
			assert.Equal(t, "example.com:5432", dialled)
			handshake := <-handshakes
			if tc.trusted {
				require.NoError(t, handshake)
				return
			}
			require.Error(t, handshake)
			require.ErrorAs(t, err, new(x509.UnknownAuthorityError))
		})
	}
}

// BeforeConnect changes a connection's credentials, and is refused a change to
// what a setting sets, by the setting's name.
func TestHooks_BeforeConnectChangesNoSetting(t *testing.T) {
	errToken := errors.New("fetching a token")
	for _, tc := range []struct {
		name    string
		edit    func(*pgx.ConnConfig) error
		wantErr string
	}{
		{"a password", func(c *pgx.ConnConfig) error { c.Password = "rotated"; return nil }, ""},
		{"a session parameter no setting sets", func(c *pgx.ConnConfig) error { c.RuntimeParams["lock_timeout"] = "1s"; return nil }, ""},
		{"its own failure", func(*pgx.ConnConfig) error { return errToken }, "fetching a token"},
		{"the execution mode", func(c *pgx.ConnConfig) error { c.DefaultQueryExecMode = pgx.QueryExecModeExec; return nil }, "BeforeConnect: changed what the default_query_exec_mode setting sets; set it there"},
		{"the statement cache", func(c *pgx.ConnConfig) error { c.StatementCacheCapacity = 0; return nil }, "BeforeConnect: changed what the statement_cache_capacity setting sets; set it there"},
		{"the description cache", func(c *pgx.ConnConfig) error { c.DescriptionCacheCapacity = 0; return nil }, "BeforeConnect: changed what the description_cache_capacity setting sets; set it there"},
		{"the connect timeout", func(c *pgx.ConnConfig) error { c.ConnectTimeout = time.Hour; return nil }, "BeforeConnect: changed what the reader.connect_timeout setting sets; set it there"},
		{"a session timeout its setting sets", func(c *pgx.ConnConfig) error { delete(c.RuntimeParams, "statement_timeout"); return nil }, "BeforeConnect: changed what the statement_timeout setting sets; set it there"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connection := defaultConnection()
			connection.Provider.StatementTimeout = 6 * time.Second
			connection.Hooks.BeforeConnect = func(_ context.Context, c *pgx.ConnConfig) error {
				editErr := tc.edit(c)
				return editErr
			}
			cfg, err := PoolConfig("postgres://app@db.example.com/app", connection, PoolDefaults(quarryconfig.PoolSettings{}), ReaderPrefix)
			require.NoError(t, err)
			err = cfg.BeforeConnect(t.Context(), cfg.ConnConfig.Copy())
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

// A hook has connect_timeout to return in, since the pool opens a connection
// under no deadline of its own.
func TestHooks_RunWithinTheConnectTimeout(t *testing.T) {
	var before, after bool
	cfg := hookedPool(t, "postgres://app@db.example.com/app", Hooks{
		BeforeConnect: func(ctx context.Context, _ *pgx.ConnConfig) error { _, before = ctx.Deadline(); return nil },
		AfterConnect:  func(ctx context.Context, _ *pgx.Conn) error { _, after = ctx.Deadline(); return nil },
	})
	require.NoError(t, cfg.BeforeConnect(t.Context(), cfg.ConnConfig.Copy()))
	require.NoError(t, cfg.AfterConnect(t.Context(), nil))
	assert.True(t, before)
	assert.True(t, after)
}
