package managed

import (
	"testing"
	"time"
)

func testSite(name, domain string, uid uint32) Site {
	return Site{Name: name, Domain: domain, Aliases: []string{}, UID: uid, PHP: true, CreatedAt: time.Unix(0, 0)}
}

func TestCronValidation(t *testing.T) {
	for _, valid := range []string{"*/5 * * * *", "0 3 * * 1-5", "@daily", "15,45 8-18 1 1,6 0"} {
		if !ValidCronSchedule(valid) {
			t.Errorf("%q should be valid", valid)
		}
	}
	for _, invalid := range []string{"", "* * * *", "60 * * * *", "*/0 * * * *", "@reboot", "5-1 * * * *", "* * * * * *"} {
		if ValidCronSchedule(invalid) {
			t.Errorf("%q should be invalid", invalid)
		}
	}
	if ValidCronCommand("php a.php\nrm -rf /") || ValidCronCommand("") {
		t.Error("multi-line or empty commands must be rejected")
	}
}

func TestRegistryRejectsDuplicateHostsAndUnknownPackages(t *testing.T) {
	a := testSite("nusa-s-aaaaaaaaaa", "a.example", 2001)
	b := testSite("nusa-s-bbbbbbbbbb", "b.example", 2002)
	b.Subdomains = []Subdomain{{Host: "blog.a.example", Dir: "blog"}}
	registry := Registry{Version: 1, Sites: []Site{a, b}}
	if err := registry.Validate(); err != nil {
		t.Fatalf("valid registry: %v", err)
	}
	registry.Sites[0].Aliases = []string{"blog.a.example"}
	if registry.Validate() == nil {
		t.Fatal("alias colliding with another site's subdomain must be rejected")
	}
	registry.Sites[0].Aliases = []string{}
	registry.Sites[0].Package = "pro"
	if registry.Validate() == nil {
		t.Fatal("unknown package must be rejected")
	}
	registry.Packages = []Package{{Name: "pro", DiskMB: 2048, Inodes: 100000, PHPMemoryMB: 512, Workers: 10, UploadMB: 64}}
	if err := registry.Validate(); err != nil {
		t.Fatalf("defined package: %v", err)
	}
	if got := registry.PackageFor(registry.Sites[0]); got.DiskMB != 2048 {
		t.Fatalf("PackageFor = %+v", got)
	}
	registry.Packages = append(registry.Packages, Package{Name: DefaultPackage, DiskMB: 1, Inodes: 1, PHPMemoryMB: 64, Workers: 1, UploadMB: 1})
	if registry.Validate() == nil {
		t.Fatal("reserved package name must be rejected")
	}
}

func TestPHPSettingsCappedByPackage(t *testing.T) {
	plan := Package{Name: "small", PHPMemoryMB: 128, UploadMB: 16}
	got := PHPSettings{MemoryMB: 512, UploadMB: 8, MaxExecution: 30, DisplayErrors: true}.Effective(plan)
	if got != (PHPSettings{MemoryMB: 128, UploadMB: 8, MaxExecution: 30, DisplayErrors: true}) {
		t.Fatalf("Effective = %+v", got)
	}
	if got := (PHPSettings{}).Effective(plan); got.MemoryMB != 128 || got.UploadMB != 16 || got.MaxExecution != DefaultMaxExecution {
		t.Fatalf("defaults = %+v", got)
	}
	site := testSite("nusa-s-aaaaaaaaaa", "a.example", 2001)
	site.PHPSettings = &PHPSettings{MaxExecution: 600}
	if (Registry{Version: 1, Sites: []Site{site}}).Validate() == nil {
		t.Fatal("max_execution above the FastCGI deadline must be rejected")
	}
}
