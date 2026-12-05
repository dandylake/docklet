package activity

import "testing"

func TestMaskCommand(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"php occ status", "php occ status"},
		{"mysql -uroot -pS3cret! app", "mysql -uroot -p*** app"},
		{"mysql -u root -p app", "mysql -u root -p app"}, // -p alone asks for it
		{"psql --password=hunter2 -d app", "psql --password=*** -d app"},
		{"vault login --token s.abc123", "vault login --token ***"},
		{"cli --client-secret 'a b c' --verbose", "cli --client-secret *** --verbose"},
		{`app --api-token="x y" run`, "app --api-token=*** run"},
		{"DB_PASSWORD=pw ./migrate", "DB_PASSWORD=*** ./migrate"},
		{"export api_key=abc; env | grep KEY", "export api_key=***; env | grep KEY"},
		{"GITHUB_TOKEN='t' MYPASS=\"p q\" run", "GITHUB_TOKEN=*** MYPASS=*** run"},
		{"curl https://admin:pw@example.com/x", "curl https://admin:***@example.com/x"},
		{"pg_dump postgres://u:p%40ss@db:5432/app", "pg_dump postgres://u:***@db:5432/app"},
		{"LANG=C sort file", "LANG=C sort file"},
		{"ls -la /var/lib", "ls -la /var/lib"},
		{"echo a=b", "echo a=b"},
	} {
		if got := MaskCommand(c.in); got != c.want {
			t.Errorf("MaskCommand(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
