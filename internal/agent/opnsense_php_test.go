package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// opnStub doet alsof het OPNsense' modelklassen zijn, zodat het
// PHP-script hier kan lopen. Met $withDescr heeft ApiKeyField nog
// setDescription (oudere versies), anders niet (nieuwere).
const opnStub = `<?php
namespace OPNsense\Core { class Config { static $i; static function getInstance() { return self::$i ??= new Config(); } function lock() {} function save($m) {} } }
namespace OPNsense\Auth {
class Keys { public $keys = []; public $descr = null;
  function all() { return $this->keys; }
  function del($k) {}
  function add() { $k = ['key' => 'K1', 'secret' => 'S1']; $this->keys[] = $k; return $k; } }
class KeysDescr extends Keys { function setDescription($k, $d) { $this->descr = $d; } }
class Field { public $v = ''; function updateValue($v) { $this->v = $v; } function __toString() { return (string)$this->v; } }
class U { public $uid; public $apikeys; public $name; public $scope; public $descr; public $password; public $disabled; public $priv;
  function __construct() { $this->uid = new Field(); $this->apikeys = getenv('WITH_DESCR') ? new KeysDescr() : new Keys(); } }
class Users { function iterateItems() { return []; } function Add() { return new U(); } }
class User { public $user; function __construct() { $this->user = new Users(); }
  function getUserByName($n) { return null; } function generatePasswordHash($p) { return 'h'; }
  function serializeToConfig($a, $b) {} }
}
`

// TestOPNProvisionPHP: het script maakt een sleutel, met en zonder
// setDescription op ApiKeyField (testronde 30/11, punt 3).
func TestOPNProvisionPHP(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("geen php")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "script"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "script", "load_phalcon.php"), []byte(opnStub), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "provision.php")
	if err := os.WriteFile(script, []byte(opnProvisionPHP), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, withDescr := range []string{"", "1"} {
		cmd := exec.Command(php, script, "clusterforge")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "WITH_DESCR="+withDescr)
		out, err := cmd.CombinedOutput()
		var res struct{ Key, Secret, Error string }
		if jerr := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &res); err != nil || jerr != nil || res.Key != "K1" || res.Secret != "S1" {
			t.Fatalf("met setDescription=%q: %v %s", withDescr, err, out)
		}
	}
}
