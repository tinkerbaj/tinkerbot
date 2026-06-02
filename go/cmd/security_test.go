package main

import "testing"

func TestCommandSafetyCheck(t *testing.T) {
	blocked := []string{
		// Root deletion
		"rm -rf /",
		"rm -rf / && echo done",
		"rm -Rf /",
		"rm -fR /",
		"rm -rf /*",
		"rm --no-preserve-root -rf /",
		// Home deletion
		"rm -rf ~",
		"rm -rf ~/",
		"rm -rf $HOME",
		"rm -rf $HOME/",
		// Fork bomb
		":(){ :|:& };:",
		":(){:|:&};:",
		// dd to disk
		"dd if=/dev/urandom of=/dev/sda",
		"dd if=/dev/zero of=/dev/nvme0n1 bs=1M",
		// mkfs
		"mkfs.ext4 /dev/sdb1",
		"mkfs -t xfs /dev/sda",
		// wipefs
		"wipefs -a /dev/sda",
		// kill all
		"kill -9 -1",
		"kill -9 1",
		// sudo bypass
		"sudo rm -rf /",
		"sudo rm -rf ~",
		"sudo mkfs.ext4 /dev/sdb",
		// chmod
		"chmod 777 /",
		"chmod a+rwx /",
	}
	for _, cmd := range blocked {
		ok, reason := commandSafetyCheck(cmd)
		if !ok {
			t.Errorf("commandSafetyCheck(%q) should be blocked but was allowed", cmd)
		} else {
			t.Logf("blocked %q — %s", cmd, reason)
		}
	}

	allowed := []string{
		// Normal ops
		"rm -rf ./tmp",
		"rm -rf /tmp/mydir",
		"rm -f output.txt",
		"rm -rf ~/project/build",
		"go build ./...",
		"go test ./...",
		"npm install",
		"npm run build",
		"git add -A",
		"git status",
		"docker build -t myapp .",
		"python test.py",
		"ls -la",
		"cat README.md",
		"curl https://api.example.com/data",
		// dd to file (not a device)
		"dd if=/dev/urandom of=random.bin bs=1k count=10",
		// mktemp (not mkfs)
		"mktemp /tmp/myfile.XXXX",
		// chmod on a file
		"chmod +x ./script.sh",
		"chmod 755 mydir",
	}
	for _, cmd := range allowed {
		ok, reason := commandSafetyCheck(cmd)
		if ok {
			t.Errorf("commandSafetyCheck(%q) incorrectly blocked: %s", cmd, reason)
		}
	}
}

func TestSQLSafetyCheck(t *testing.T) {
	blocked := []string{
		"DROP TABLE users",
		"drop table users",
		"DROP DATABASE mydb",
		"DROP SCHEMA public CASCADE",
		"TRUNCATE users",
		"TRUNCATE TABLE orders",
		"DELETE FROM users",
		"DELETE FROM orders WHERE 1=1",
		"UPDATE users SET active=false",
		"ALTER SYSTEM SET max_connections=10",
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity",
	}
	for _, q := range blocked {
		ok, reason := sqlSafetyCheck(q)
		if !ok {
			t.Errorf("sqlSafetyCheck(%q) should be blocked but was allowed", q)
		} else {
			t.Logf("blocked %q — %s", q, reason)
		}
	}

	allowed := []string{
		"SELECT * FROM users",
		"SELECT id, name FROM users WHERE active = true",
		"INSERT INTO events (name) VALUES ('login')",
		"UPDATE users SET last_seen = NOW() WHERE id = 42",
		"DELETE FROM sessions WHERE expires_at < NOW()",
		"CREATE TABLE IF NOT EXISTS logs (id SERIAL PRIMARY KEY)",
		"SELECT COUNT(*) FROM orders GROUP BY status",
		// Multiline
		"SELECT *\nFROM users\nWHERE id = 1",
	}
	for _, q := range allowed {
		ok, reason := sqlSafetyCheck(q)
		if ok {
			t.Errorf("sqlSafetyCheck(%q) incorrectly blocked: %s", q, reason)
		}
	}
}
