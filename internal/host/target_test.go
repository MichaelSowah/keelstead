// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// Stands in for Laravel: "reports" is another database, "same" is ours.
const targetApp = `<?php
class Conn {
    function __construct(public $name) {}
    function getDriverName() { return 'pgsql'; }
    function getConfig($key) { return '/var/run/postgresql'; }
    function getPdo() { return $this; }
    function query($sql) { return $this; }
    function fetch($mode) { return [$this->name === 'reports' ? 'other' : 'managed', 'ddl', null]; }
}
return new class extends ArrayObject {
    function configurationIsCached() { return false; }
    function make($name) { return $this; }
    function bootstrap() {}
    function offsetGet(mixed $key): mixed { return $this; }
    function connection($name = null) {
        if (! in_array($name, [null, 'pgsql', 'same', 'reports'], true)) { throw new InvalidArgumentException; }
        return new Conn($name);
    }
    function get($key, $default = null) { return ['log.connection' => 'reports', 'log.same' => 'same'][$key] ?? $default; }
    function repositoryExists() { return false; }
    function paths() { return []; }
    function databasePath($dir) { return '.'; }
    function getMigrationFiles($dirs) { return ['2026_01_01_000000_example' => 'migration.php']; }
    function getRequire($file) { return require $file; }
};
`

// Every connection a migration names is checked, however it is written.
func TestTargetNamesConnections(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("needs PHP")
	}
	if exec.Command(php, "-r", "exit(PHP_VERSION_ID < 80100 ? 1 : 0);").Run() != nil {
		t.Skip("needs PHP 8.1")
	}
	ours, refused := true, false
	for body, want := range map[string]bool{
		"return;":                                                     ours,
		"DB::connection('reports');":                                  refused,
		"DB::connection(\"reports\");":                                refused,
		"DB::connection ('reports');":                                 refused,
		"DB::\n connection(\n'reports',\n);":                          refused,
		"DB::connection(name: 'reports');":                            refused,
		"DB::connection(/* why */ 'reports');":                        refused,
		"DB::CONNECTION('reports');":                                  refused,
		"\\Illuminate\\Support\\Facades\\DB::connection('reports');":  refused,
		"app('db')->connection('reports');":                           refused,
		"app('db')?->connection('reports');":                          refused,
		"DB::usingConnection('reports', fn () => 1);":                 refused,
		"DB::usingConnection(callback: fn () => 1, name: 'reports');": refused,
		"DB::setDefaultConnection('reports');":                        refused,
		"DB::reconnect('reports');":                                   refused,
		"Log::on('reports')->delete();":                               refused,
		"(new Log)->setConnection('reports')->save();":                refused,
		"new class { protected $connection = 'reports'; };":           refused,
		"DB::connection('same'); DB::connection('reports');":          refused,
		"DB::connection('same');":                                     ours,
		"DB::connection(name: 'same')->table('a');":                   ours,
		"DB::connection();":                                           ours,
		"DB::connection(null);":                                       ours,
		"// DB::connection('reports');":                               ours,
		"# DB::connection('reports');":                                ours,
		"/* DB::connection('reports'); */":                            ours,
		"$a = \"DB::connection('reports')\";":                         ours,
		"$a = <<<'X'\nDB::connection('reports')\nX;":                  ours,
		"$t->on('reports')->references('id');":                        ours,
		"connection('reports');":                                      ours,
		// Values that packages use are looked up, other expressions refuse.
		"Schema::connection($this->getConnection());":   ours,
		"Schema::connection($this->connection);":        ours,
		"Schema::connection(config('log.same'));":       ours,
		"Schema::connection(config('log.missing'));":    ours,
		"Schema::connection(config('log.connection'));": refused,
		"DB::connection($name);":                        refused,
		"DB::connection('rep'.'orts');":                 refused,
		"DB::connection('same' ?: 'reports');":          refused,
		"DB::connection(\"rep\\x6frts\");":              refused,
		"DB::connection(...);":                          refused,
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "vendor"), 0700))
			must(t, os.Mkdir(filepath.Join(dir, "bootstrap"), 0700))
			must(t, os.WriteFile(filepath.Join(dir, "vendor/autoload.php"), []byte("<?php\n"), 0600))
			must(t, os.WriteFile(filepath.Join(dir, "bootstrap/app.php"), []byte(targetApp), 0600))
			file := filepath.Join(dir, "migration.php")
			must(t, os.WriteFile(file, []byte("<?php\nreturn new class {\n    protected $connection;\n    public function getConnection() { return $this->connection; }\n    public function up() {\n"+body+"\n    }\n};\n"), 0600))
			if out, e := exec.Command(php, "-l", file).CombinedOutput(); e != nil {
				t.Fatalf("%s", out)
			}
			c := exec.Command(php, targetCommand("token", site.Database{Real: "managed", Owner: "ddl", Engine: site.PostgreSQL})[1:]...)
			c.Dir = dir
			out, e := c.Output()
			if got := e == nil && strings.Contains(string(out), answer("token")); got != want {
				t.Fatalf("accepted %v, want %v: %v %q", got, want, e, out)
			}
		})
	}
}
