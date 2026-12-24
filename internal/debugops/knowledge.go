package debugops

import (
	"sort"
	"strings"
)

// Topic is one entry in Atlas's built-in debugging reference. Entries are
// original, condensed root-cause playbooks: symptoms, checks, discriminating
// experiments and common mistakes for one class of defect.
type Topic struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	Summary     string   `json:"summary"`
	Symptoms    []string `json:"symptoms,omitempty"`
	Checks      []string `json:"checks,omitempty"`
	Experiments []string `json:"experiments,omitempty"`
	Pitfalls    []string `json:"pitfalls,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

var topics = []Topic{
	{
		ID: "nil-deref", Title: "Nil, null and undefined dereference", Category: "State",
		Summary: "A value that should be initialized is nil, null, undefined or a typed nil interface when code reads a field, calls a method or iterates it.",
		Symptoms: []string{
			"panic: runtime error: invalid memory address or nil pointer dereference",
			"NullPointerException, null reference, NoneType has no attribute",
			"TypeError: Cannot read properties of undefined (reading 'x')",
		},
		Checks: []string{
			"Find the last successful assignment to the value and the first point where it became invalid.",
			"Check every error branch and early return that may produce a zero value alongside a nil error.",
			"Distinguish a nil interface from an interface holding a typed nil pointer.",
			"Verify that maps, slices, response bodies and decoded structs are initialized on this path.",
		},
		Experiments: []string{
			"Place a breakpoint or logpoint immediately before the failing dereference and print the value, its type and whether initialization ran.",
			"Call the failing function with the smallest input that enters the faulty branch and compare with a passing input.",
			"Add a temporary guard that returns an error with the invalid key/state; if the failure disappears, trace who supplied the missing value.",
		},
		Pitfalls: []string{
			"Adding a nil check at the dereference hides the producer defect unless you prove why the value was absent.",
			"Zero values can be valid; confirm the contract before treating every nil as a bug.",
		},
		Tags: []string{"nil", "null", "undefined", "panic", "nil-pointer", "nullpointerexception", "none", "bos", "isaretci"},
	},
	{
		ID: "bounds", Title: "Index, slice and memory bounds", Category: "Memory safety",
		Summary: "An index, length, offset or buffer length disagrees with the actual data size, causing out-of-range access or memory corruption.",
		Symptoms: []string{
			"index out of range, slice bounds out of range, IndexError, ArrayIndexOutOfBounds",
			"Segmentation fault, AddressSanitizer heap-buffer-overflow or stack-buffer-overflow",
		},
		Checks: []string{
			"Compare the index expression with len/capacity/size using the exact same units and off-by-one boundary.",
			"Test empty input, single-element input, exactly-at-limit input and one-past-limit input.",
			"Check integer conversions (signed/unsigned, 32/64-bit) and pointer arithmetic near the end of a buffer.",
			"Confirm whether the failure is a read past the end, a write past the end, or a stale length after reallocation.",
		},
		Experiments: []string{
			"Run the reproducer under the language's bounds or memory sanitizer and inspect the first invalid access, not the later crash.",
			"Print length, index, offset and capacity at the boundary; replace the corrupted copy with a minimal valid buffer.",
			"Binary-search the input size or element count to find the exact first failing boundary.",
		},
		Pitfalls: []string{
			"In C/C++ the crashing read may be far from the corrupting write; follow allocation and lifetime, not only the reported line.",
			"Loop conditions that look symmetric can differ at the final index; test with zero and one element.",
		},
		Tags: []string{"bounds", "index", "slice", "out-of-range", "segfault", "asan", "buffer", "belirtec", "dizi"},
	},
	{
		ID: "concurrency", Title: "Data races and unsynchronized state", Category: "Concurrency",
		Summary: "Two goroutines, threads or async tasks access shared state without a happens-before relationship, producing lost updates, torn reads or intermittent panics.",
		Symptoms: []string{
			"concurrent map read and map write, concurrent map writes",
			"WARNING: DATA RACE, ThreadSanitizer, intermittent missing updates",
			"race detector reports one goroutine writes while another reads",
		},
		Checks: []string{
			"Identify every owner and lifetime of the shared object; confirm which synchronization primitive orders each access.",
			"Check map, slice header, counter, cache and connection pool accesses that escape their owning goroutine.",
			"Look for a capture of a loop variable, response writer or request context used after the handler returns.",
			"Confirm whether the race is the root cause or only makes an existing invariant violation visible.",
		},
		Experiments: []string{
			"Run the smallest reproducer under the race detector several times with matched conditions and preserve the full report.",
			"Replace shared mutation with a channel or mutex/atomic and confirm the race disappears without changing timing assumptions.",
			"Increase concurrency only after the single-threaded behavior is correct; use barriers in the reproducer rather than sleeps.",
		},
		Pitfalls: []string{
			"A clean race run does not rule out logical races or deadlocks.",
			"Adding sleeps or retries usually changes timing without establishing ownership.",
		},
		Tags: []string{"race", "concurrent", "map", "data-race", "thread", "goroutine", "paralel", "yaris"},
	},
	{
		ID: "deadlock", Title: "Deadlocks, lock contention and stuck work", Category: "Concurrency",
		Summary: "Execution stops making progress because of lock ordering, unbuffered channel ownership, connection pool exhaustion or waiting without cancellation.",
		Symptoms: []string{
			"all goroutines are asleep - deadlock, database is locked, lock wait timeout",
			"request hangs forever, context cancellation ignored, pool waiters never served",
		},
		Checks: []string{
			"List every lock/channel/pool resource each path acquires and the order it acquires them in.",
			"Look for a lock held across network I/O, callbacks, another lock or a blocking channel send.",
			"Check whether every wait selects on context cancellation and whether the buffer size matches producer/consumer counts.",
			"Confirm whether transactions or rows remain open while a second connection is requested.",
		},
		Experiments: []string{
			"Capture a goroutine dump, thread dump or stack sample while stuck and compare waiters with lock owners.",
			"Reduce to two concurrent operations and force the suspected order with a barrier; confirm with a strict timeout.",
			"Free the suspected holder (remove one lock or move I/O outside the critical section) and verify progress returns.",
		},
		Pitfalls: []string{
			"Increasing timeouts or pool sizes only postpones contention; prove the ordering or ownership defect first.",
			"A missing response may be a timeout wrapper around a deadlock, so preserve the lowest-level wait state.",
		},
		Tags: []string{"deadlock", "lock", "mutex", "hung", "hang", "channel", "pool", "kilit", "donma"},
	},
	{
		ID: "resource-leak", Title: "Leaked resources and exhaustion", Category: "Resources",
		Summary: "File descriptors, sockets, response bodies, database connections, timers or workers are not released, so the process eventually fails under load.",
		Symptoms: []string{
			"too many open files, connection pool exhausted, too many connections",
			"out of memory, memory limit exceeded, OOMKilled, latency grows with uptime",
		},
		Checks: []string{
			"Trace ownership of every opened file, socket, response body, transaction, statement, timer and goroutine.",
			"Check error paths, early returns and panics; deferred cleanup inside loops runs at function exit, not loop exit.",
			"Confirm every spawned goroutine or worker has an exit condition and cancellation path.",
			"Compare resource metrics before and after repeated requests with the same workload.",
		},
		Experiments: []string{
			"Run the reproducer in a loop and record descriptor count, heap usage or goroutine count between iterations.",
			"Comment out the suspected acquire operation or add explicit release; if growth stops, inspect every exit path.",
			"Capture a heap or goroutine profile and compare retained objects with the expected request lifetime.",
		},
		Pitfalls: []string{
			"Garbage collection does not release descriptors, timers or goroutines deterministically.",
			"Connection pool limits can mask a leak until traffic rises; test sustained load instead of a single request.",
		},
		Tags: []string{"leak", "descriptor", "fd", "oom", "memory", "pool", "goroutine-leak", "sizinti", "kaynak"},
	},
	{
		ID: "memory", Title: "Heap growth, retention and native memory", Category: "Resources",
		Summary:  "Live objects stay reachable longer than intended or native allocations bypass the managed heap, causing steady memory growth or sudden allocation failure.",
		Symptoms: []string{"heap out of memory, OOMKilled, RSS keeps growing, allocation failure", "goroutine leak, cache never evicted, large objects retained"},
		Checks: []string{
			"Identify the dominant retained allocation and the reference chain that keeps it alive.",
			"Check unbounded caches, append-to-slice backing arrays, global registries and closures capturing large objects.",
			"Separate managed heap usage from native memory and container limits.",
			"Check request size limits and whether bodies are streamed or buffered entirely.",
		},
		Experiments: []string{
			"Capture heap profiles before and after a repeated workload and diff the top allocation sites.",
			"Force a GC/shutdown of idle workers and verify whether memory returns; if not, find the owner holding references.",
			"Cap the suspected input or cache size and compare memory growth over equal iteration counts.",
		},
		Pitfalls: []string{
			"RSS can lag heap release; compare allocations and live objects rather than one number.",
			"An OOM kill may be native memory or a runtime limit, not a managed-heap leak.",
		},
		Tags: []string{"memory", "heap", "oom", "rss", "leak", "allocation", "bellek"},
	},
	{
		ID: "serialization", Title: "Serialization and parsing failures", Category: "Data",
		Summary: "Input does not match the expected wire format, type or schema, or the wrong serializer/decoder reads the data.",
		Symptoms: []string{
			"unexpected end of JSON input, invalid character looking for value, cannot unmarshal",
			"EOF while parsing, JSONDecodeError, invalid wire type, protobuf unmarshal error",
		},
		Checks: []string{
			"Capture the raw payload bytes, content type, encoding and actual length before parsing.",
			"Compare the declared schema/types with the payload (numbers versus strings, nullability, extra/missing fields).",
			"Check whether a stream, connection or response body was already read or closed by another owner.",
			"Test empty body, truncated body, wrong content type and valid body with an extra field.",
		},
		Experiments: []string{
			"Log a bounded, redacted prefix of the raw body and the decoder error; replay the exact bytes offline.",
			"Decode into a permissive structure first (map/raw message) to locate the field whose type differs.",
			"Reproduce with the smallest valid document and add one field at a time until parsing fails.",
		},
		Pitfalls: []string{
			"Pretty-printed JSON may hide a trailing comma or duplicate key only visible in raw bytes.",
			"Retrying a parse error on a stream can consume data the caller still needs.",
		},
		Tags: []string{"json", "yaml", "xml", "parse", "unmarshal", "eof", "serialization", "serialize", "cozumleme"},
	},
	{
		ID: "encoding", Title: "Encoding, charset and binary data", Category: "Data",
		Summary: "Bytes are decoded or encoded with the wrong codec, charset or byte order, producing replacement characters, invalid sequences or corrupted lengths.",
		Symptoms: []string{
			"invalid UTF-8, invalid byte sequence, UnicodeDecodeError, illegal byte sequence, mojibake",
			"garbled text, truncated multibyte characters, wrong endianness",
		},
		Checks: []string{
			"Confirm the bytes' producer encoding versus the consumer decoding step.",
			"Check Content-Type charset, database collation, locale, BOM and Windows code page differences.",
			"Verify that byte length and rune/character length are not mixed in slicing or validation.",
			"Check base64/hex/url-encoding layers for double encoding or missing padding.",
		},
		Experiments: []string{
			"Inspect the raw bytes in hex and decode with explicit UTF-8/UTF-16/charset settings.",
			"Run the reproducer with a non-ASCII sample containing multibyte characters and emoji.",
			"Round-trip the value through encode/decode at each boundary and find the first step that changes bytes.",
		},
		Pitfalls: []string{
			"Replacing invalid sequences with a placeholder can hide where the corruption occurred.",
			"A terminal or console code page can display mojibake even when stored bytes are correct.",
		},
		Tags: []string{"utf-8", "encoding", "charset", "unicode", "mojibake", "base64", "kodlama"},
	},
	{
		ID: "time", Title: "Time, timezone, clocks and deadlines", Category: "Time",
		Summary: "Wall-clock time, timezone rules, monotonic versus wall clocks or deadline propagation change ordering or expired-state decisions.",
		Symptoms: []string{
			"context deadline exceeded, timeout after N seconds, clock skew, timezone/DST mismatch",
			"tests fail around midnight or in another timezone, timer fires early or never",
		},
		Checks: []string{
			"Determine whether the code needs wall time (calendar events) or monotonic elapsed time (timeouts, metrics).",
			"Check where timestamps are parsed, truncated (seconds vs milliseconds), compared and serialized.",
			"Confirm which layer owns the deadline and whether child work derives from a canceled context.",
			"Test around timezone boundaries, DST transitions, leap days and clock changes.",
		},
		Experiments: []string{
			"Inject a controlled clock or passthrough fake in a test and advance it explicitly.",
			"Log the deadline, start time, elapsed monotonic time and timezone at each boundary.",
			"Run the same input with UTC versus the failing timezone and compare the decisions.",
		},
		Pitfalls: []string{
			"Increasing a timeout may hide a leaked deadline or a child context canceled by its parent.",
			"String comparison of timestamps in different offsets is not chronological.",
		},
		Tags: []string{"time", "timezone", "utc", "dst", "clock", "deadline", "timeout", "zaman", "saat"},
	},
	{
		ID: "network", Title: "Network, DNS and TLS failures", Category: "Network",
		Summary: "A connection fails at name resolution, routing, proxy, TLS handshake or protocol level before application logic runs.",
		Symptoms: []string{
			"connection refused, ECONNREFUSED, no such host, network unreachable, i/o timeout",
			"TLS handshake failed, x509 certificate verify failed, broken pipe, connection reset by peer",
		},
		Checks: []string{
			"Resolve the exact host and port from the failing environment (container, CI, proxy, IPv4/IPv6).",
			"Check whether the service is listening, firewalled, behind a proxy or using a different TLS trust store.",
			"Verify request path/SNI/Host header and whether the peer supports the selected protocol and certificate chain.",
			"Separate connect timeout from response timeout and from application-level timeouts.",
		},
		Experiments: []string{
			"Test the same endpoint with the system resolver tools and another client; preserve the exact error text.",
			"Compare environment proxy/CA variables between failing and working shells or hosts.",
			"Point the client at a local test listener and inspect whether the request arrives and whether TLS completes.",
		},
		Pitfalls: []string{
			"localhost resolution may prefer IPv6 ::1 while the server listens only on 127.0.0.1 (or the reverse).",
			"A retry loop can turn one DNS failure into a request storm; bound attempts and preserve the first error.",
		},
		Tags: []string{"network", "dns", "tls", "ssl", "timeout", "connection", "refused", "x509", "ag"},
	},
	{
		ID: "database", Title: "SQL, transactions and persistence", Category: "Data",
		Summary: "Queries, schema, transactions, constraints or connection state disagree with the application's data expectations.",
		Symptoms: []string{
			"SQLSTATE, no rows in result set, no such table, constraint failed, unique conflict",
			"deadlock found, lock wait timeout, migration drift, stale reads",
		},
		Checks: []string{
			"Capture the exact SQL, bound values and schema/migration version; verify the table and columns exist.",
			"Check transaction boundaries, isolation, rows affected, and whether connections are returned to the pool.",
			"Confirm that nullable columns, defaults and timestamp types match the scanned structs.",
			"Verify whether tests use a different database engine, SQLite dialect or migration state.",
		},
		Experiments: []string{
			"Run the query against a copy of the failing data and compare the query plan and affected rows.",
			"Roll back the transaction in a test and inspect state before and after each statement.",
			"Use two concurrent transactions on the same rows to reproduce locking or isolation behavior.",
		},
		Pitfalls: []string{
			"Tiny fixtures hide missing indexes, cardinality issues and ordering assumptions.",
			"Auto-migration may succeed instead of failing on drift; inspect the actual schema.",
		},
		Tags: []string{"sql", "database", "postgres", "sqlite", "mysql", "transaction", "migration", "veritabani", "sorgu"},
	},
	{
		ID: "environment", Title: "Environment, configuration and dependencies", Category: "Environment",
		Summary: "The failing runtime differs from the working one in working directory, PATH, environment variables, installed binaries, package versions or feature flags.",
		Symptoms: []string{
			"command not found, no such file or directory, ENOENT, module not found, cannot find package",
			"works locally but fails in CI/container, wrong config value, missing environment variable",
		},
		Checks: []string{
			"Compare the exact working directory, executable resolution, environment variables and versions between environments.",
			"Check relative path resolution, symlinks, case sensitivity and file permissions.",
			"Inspect lockfiles and installed package versions versus declared constraints.",
			"Confirm which config file and precedence layer is active; print the effective config with secrets redacted.",
		},
		Experiments: []string{
			"Run the minimal command in both environments and diff the resolved values.",
			"Set only the suspected variable or path override and confirm the failure appears/disappears.",
			"Run the program from a directory outside the project and compare resolution roots.",
		},
		Pitfalls: []string{
			"PATH differences in shells, IDEs and services are common; a wrapped launcher may not inherit your shell.",
			"Installing a newer checker or tool may introduce new failures unrelated to the original bug.",
		},
		Tags: []string{"environment", "config", "path", "enoent", "module", "dependency", "ortam", "yapilandirma"},
	},
	{
		ID: "auth-permission", Title: "Authentication, permission and access checks", Category: "Security boundary",
		Summary:  "A request or process is rejected because credentials, roles, tenant scope, filesystem permissions or network policy are missing or mismatched.",
		Symptoms: []string{"permission denied, EACCES, EPERM, access denied", "401 Unauthorized, 403 Forbidden, invalid/expired token, CSRF rejection"},
		Checks: []string{
			"Identify the enforcing boundary and the principal, token audience/expiry, role and tenant it evaluates.",
			"Check filesystem ACLs/ownership and process user/umask for native failures.",
			"Confirm whether the token is sent as the expected scheme and whether clock skew affects expiry.",
			"Verify that test credentials point at the same environment/tenant as the target data.",
		},
		Experiments: []string{
			"Replay the request with a fresh known-valid credential and compare the decision.",
			"Decode token claims and inspect audience, issuer, scopes and expiry without logging the secret.",
			"Switch to a temporary directory or test account with known permissions to isolate the boundary.",
		},
		Pitfalls: []string{
			"Do not weaken enforcement to make the symptom disappear; prove whether the caller or the policy is wrong.",
			"Logging full authorization headers exposes credentials; redact tokens in evidence.",
		},
		Tags: []string{"permission", "auth", "401", "403", "token", "csrf", "izin", "yetki"},
	},
	{
		ID: "frontend", Title: "Browser, DOM and reactive UI failures", Category: "Frontend",
		Summary: "Client-side state, rendering, hydration, event ordering or browser API differences cause a broken or looping interface.",
		Symptoms: []string{
			"Minimum React error, hydration mismatch, maximum update depth exceeded",
			"Cannot read properties of undefined, DOM element missing, event not fired, stuck loading state",
		},
		Checks: []string{
			"Reproduce with the exact DOM, viewport and network responses; capture console errors and the failing request.",
			"Trace the state value from producer (API/props/store) to the component that renders or reads it.",
			"Check effects for missing dependencies, unstable object identities, cleanup and asynchronous race conditions.",
			"Distinguish server-rendered HTML from client hydration state and compare the rendered DOM with the expected markup.",
		},
		Experiments: []string{
			"Use browser automation to capture the DOM snapshot, console/exception entries and network traffic at failure time.",
			"Freeze or stub one API response to test whether the component handles empty, loading and error shapes.",
			"Toggle one state update or effect at a time and observe whether the loop or crash follows it.",
		},
		Pitfalls: []string{
			"Production bundles minify component names; use source maps or console stacks before guessing from names.",
			"Waiting longer for a spinner hides a rejected promise or missing state transition.",
		},
		Tags: []string{"frontend", "browser", "react", "dom", "hydration", "console", "ui", "tarayici", "arayuz"},
	},
	{
		ID: "build", Title: "Compilation, typing and build tooling", Category: "Build",
		Summary: "Source code or toolchain configuration does not compile or types do not line up, often because of mixed versions, stale caches or interface drift.",
		Symptoms: []string{
			"syntax error, undefined symbol, cannot use value as type, type does not implement",
			"TS error codes, ImportError at build time, stale generated code",
		},
		Checks: []string{
			"Read the first compiler error, not the cascade after it; confirm the exact file, line and tool version.",
			"Check for stale generated files, build caches, build tags and multiple language/tool versions.",
			"Verify interface/implementation signatures, generics constraints and nilable types.",
			"Confirm whether the failing package is actually included in the build target.",
		},
		Experiments: []string{
			"Run the narrowest compile or typecheck command for the failing package with verbose diagnostics.",
			"Clean the relevant build cache and rebuild once; compare the error if it changes.",
			"Comment out or stub the newest change to see whether the error follows it.",
		},
		Pitfalls: []string{
			"Fixing errors one by one can hide the first root error; preserve the original output.",
			"Generated code edits are overwritten; fix the generator or schema instead.",
		},
		Tags: []string{"build", "compile", "typescript", "type error", "syntax", "tooling", "derleme"},
	},
	{
		ID: "test-failure", Title: "Test assertions, fixtures and contracts", Category: "Testing",
		Summary:  "A test fails because the expected contract, fixture, mock or ordering assumption differs from actual behavior; verify whether the test or implementation is wrong.",
		Symptoms: []string{"FAIL, assertion failed, expected X but got Y, want X got Y", "test passes alone but fails with others, flaky assertion"},
		Checks: []string{
			"Quote the exact expected and actual values with types and lengths; do not infer from the test name.",
			"Check fixture state, shared globals, ordering, time/randomness and cleanup between tests.",
			"Confirm the expected behavior against the product contract or callers, not only the current implementation.",
			"Reproduce the single test alone, then with its package, then with the full suite.",
		},
		Experiments: []string{
			"Run only the failing test with verbose output and a fixed seed/time if applicable.",
			"Log or break at the assertion and inspect both sides of the comparison.",
			"Add a minimal regression test that captures the expected invariant before changing production code.",
		},
		Pitfalls: []string{
			"Updating the assertion to match current output can enshrine a real bug.",
			"Mocks can drift from real behavior; check one integration boundary if the contract matters.",
		},
		Tags: []string{"test", "assert", "fixture", "mock", "fail", "regression", "test failure", "test hata"},
	},
	{
		ID: "filesystem", Title: "Filesystem, paths and IO errors", Category: "IO",
		Summary: "The wrong path, missing directory, insufficient space, permissions or Windows/Unix path semantics break file operations.",
		Symptoms: []string{
			"no such file or directory, path too long, is a directory, not a directory",
			"no space left on device, read-only file system, file locked, sharing violation",
		},
		Checks: []string{
			"Print the fully resolved path, working directory and whether it exists before opening.",
			"Check separator/case sensitivity, symlinks, long paths, reserved names and trailing separators across OSes.",
			"Confirm parent directories exist, disk has space and the process can write there.",
			"Check whether another process or the same process holds an exclusive handle (especially on Windows).",
		},
		Experiments: []string{
			"Create the smallest file operation reproducer outside the application and compare.",
			"Use an absolute path in a short temporary directory to eliminate relative-path and length issues.",
			"Open the file, read metadata and write one byte in a small script to isolate the failing operation.",
		},
		Pitfalls: []string{
			"Cleaning up or recreating a directory can delete user data; test in a temporary workspace.",
			"Case-insensitive Windows paths hide casing bugs that fail on Linux.",
		},
		Tags: []string{"file", "filesystem", "path", "io", "disk", "enoent", "dosya"},
	},
	{
		ID: "flaky", Title: "Intermittent failures and nondeterminism", Category: "Testing",
		Summary: "The failure depends on timing, ordering, randomness, concurrency, network conditions or leaked state between runs.",
		Symptoms: []string{
			"flaky, intermittent, sometimes fails, nondeterministic, only fails under load",
			"passes on rerun, different results with same input, order-dependent failure",
		},
		Checks: []string{
			"Measure failure rate over a stated number of runs under stated conditions; keep seeds and order.",
			"Run the test alone, with neighbours, in shuffled order and with randomized seeds.",
			"Look for shared global state, caches, timers, port reuse, temp directories and unfinished background work.",
			"Check whether instrumentation changes timing and masks the failure.",
		},
		Experiments: []string{
			"Preserve the failing seed/order and replay it; force the suspected interleaving with barriers rather than sleeps.",
			"Run with the race or concurrency sanitizer and compare instrumented versus ordinary runs.",
			"Bisect the failing sequence of operations or inputs to find the minimal trigger.",
		},
		Pitfalls: []string{
			"Zero failures in a short run does not prove a flake is fixed.",
			"Retries with sleeps often hide the ordering defect and slow down the suite.",
		},
		Tags: []string{"flaky", "intermittent", "nondeterministic", "order", "timing", "race", "kararsiz"},
	},
	{
		ID: "cache", Title: "Stale caches and invalidation bugs", Category: "Data",
		Summary: "Cached values survive invalidation, keys omit a relevant dimension or expiry logic serves data inconsistent with the source of truth.",
		Symptoms: []string{
			"stale data after update, cache key missing tenant/version, negative cache outlives recovery",
			"works after restart/clear cache, value depends on first request",
		},
		Checks: []string{
			"List cache key fields and confirm every input that changes the value is represented.",
			"Check invalidation timing relative to transaction commit, write propagation and multi-instance deployments.",
			"Verify TTL, negative caching, thundering-herd protection and error caching behavior.",
			"Confirm whether the cache lives per process, connection, browser, CDN or database layer.",
		},
		Experiments: []string{
			"Disable the cache or restart the process and compare the behavior with the same request sequence.",
			"Log key, hit/miss and source version for each lookup around the failing change.",
			"Update the value twice with different tenants/versions and inspect which keys remain.",
		},
		Pitfalls: []string{
			"Clearing the whole cache may fix the symptom while hiding a wrong key or invalidation order.",
			"TTL is not correctness; a read-after-write guarantee needs explicit invalidation or versioning.",
		},
		Tags: []string{"cache", "stale", "ttl", "invalidation", "redis", "onbellek"},
	},
	{
		ID: "error-handling", Title: "Swallowed errors and lost causes", Category: "Reliability",
		Summary: "An error is ignored, overwritten, wrapped without preserving identity or converted into a misleading success value.",
		Symptoms: []string{
			"original error missing, cleanup error overwrote cause, catch returns success",
			"deferred close masks error, partial read treated as complete, errors.Is/As never matches",
		},
		Checks: []string{
			"Follow every error return and check whether it is logged, wrapped with %w and returned unchanged where required.",
			"Check cleanup/close calls that replace an earlier error and ignored errors from writes, flushes and scans.",
			"Confirm whether callers branch on error identity and whether wrapping preserves it.",
			"Inspect retry loops for non-idempotent operations and classify retryable versus permanent errors.",
		},
		Experiments: []string{
			"Return a synthetic error at the suspected boundary and verify whether it reaches the handler unchanged.",
			"Temporarily log each wrapped error chain to find where the cause is replaced.",
			"Remove one fallback or ignore branch and observe whether the original failure becomes visible.",
		},
		Pitfalls: []string{
			"Blanket recovery or retry hides the original defect and can duplicate writes.",
			"Returning nil after logging an error teaches callers to continue with invalid state.",
		},
		Tags: []string{"error", "swallow", "wrap", "errors.is", "cause", "cleanup", "hata"},
	},
	{
		ID: "input-validation", Title: "Unexpected input shape or validation drift", Category: "Data",
		Summary: "The input violates an assumption (empty, malformed, too large, non-UTF8, negative, duplicate) that validation does not cover or covers differently in two layers.",
		Symptoms: []string{
			"invalid input, validation failed, missing required field, unexpected null, bad request",
			"behaves differently through UI versus API, truncation, overflow",
		},
		Checks: []string{
			"Enumerate the input contract and compare validation rules at the boundary with assumptions deeper in the code.",
			"Check empty strings, whitespace, null, duplicate keys, maximum lengths, negative numbers and Unicode edge cases.",
			"Confirm normalization order (trim/case/escape/decode) is the same everywhere the value is interpreted.",
			"Verify what the server actually receives when the client/UI validates first.",
		},
		Experiments: []string{
			"Replay boundary cases against the entry point and record accepted versus rejected values.",
			"Disable client-side validation in a test client (not production) to confirm server behavior.",
			"Add a temporary assertion at the deepest function to see which assumption is violated first.",
		},
		Pitfalls: []string{
			"Validating only in one layer leaves background jobs, imports and other callers unprotected.",
			"Sanitizing in place can change the value used for matching/lookup later.",
		},
		Tags: []string{"validation", "input", "schema", "empty", "malformed", "girdi", "dogrulama"},
	},
}

// Topics returns every built-in debugging reference topic.
func Topics() []Topic {
	out := make([]Topic, len(topics))
	copy(out, topics)
	return out
}

// FindTopic returns one topic by id.
func FindTopic(id string) (Topic, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, topic := range topics {
		if topic.ID == id {
			return topic, true
		}
	}
	return Topic{}, false
}

// SearchTopics ranks topics matching query by id, title, tags and summary.
// An empty query returns all topics up to limit.
func SearchTopics(query string, limit int) []Topic {
	if limit <= 0 {
		limit = 20
	}
	query = strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		topic Topic
		score int
	}
	var results []scored
	terms := strings.Fields(query)
	for _, topic := range topics {
		haystack := strings.ToLower(strings.Join(append([]string{topic.ID, topic.Title, topic.Category, topic.Summary}, append(topic.Tags, topic.Symptoms...)...), " "))
		score := 0
		if query == "" {
			score = 1
		} else {
			for _, term := range terms {
				if strings.Contains(strings.ToLower(topic.ID), term) {
					score += 5
				}
				if strings.Contains(strings.ToLower(topic.Title), term) {
					score += 4
				}
				for _, tag := range topic.Tags {
					if strings.Contains(strings.ToLower(tag), term) || strings.Contains(term, strings.ToLower(tag)) {
						score += 3
					}
				}
				if strings.Contains(haystack, term) {
					score += 1
				}
			}
		}
		if score > 0 {
			results = append(results, scored{topic: topic, score: score})
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score == results[j].score {
			return results[i].topic.ID < results[j].topic.ID
		}
		return results[i].score > results[j].score
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]Topic, 0, len(results))
	for _, r := range results {
		out = append(out, r.topic)
	}
	return out
}
