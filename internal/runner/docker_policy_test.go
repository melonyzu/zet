package runner

import "testing"

func TestDaemonPolicy(t *testing.T) {
	base := daemonInfo{OSType: "linux", CgroupDriver: "systemd", CgroupVersion: "2", MemoryLimit: true, SwapLimit: true, CpuCfsQuota: true, PidsLimit: true, SecurityOptions: []string{"name=seccomp,profile=builtin"}}
	uid, gid, err := base.executionUser(1000, 1001, 0)
	if err != nil || uid != 1000 || gid != 1001 {
		t.Fatalf("rootful mapping: %d:%d %v", uid, gid, err)
	}
	rootless := base
	rootless.SecurityOptions = append(append([]string{}, base.SecurityOptions...), "name=rootless")
	uid, gid, err = rootless.executionUser(1000, 1001, 1000)
	if err != nil || uid != 0 || gid != 0 {
		t.Fatalf("rootless mapping: %d:%d %v", uid, gid, err)
	}
	for name, info := range map[string]daemonInfo{
		"missing cpu":    func() daemonInfo { v := base; v.CpuCfsQuota = false; return v }(),
		"missing memory": func() daemonInfo { v := base; v.MemoryLimit = false; return v }(),
		"no seccomp":     func() daemonInfo { v := base; v.SecurityOptions = nil; return v }(),
		"remapped": func() daemonInfo {
			v := base
			v.SecurityOptions = append(append([]string{}, base.SecurityOptions...), "name=userns")
			return v
		}(),
		"rootless other user": rootless,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := info.executionUser(1000, 1000, 0); err == nil {
				t.Fatal("unsafe daemon accepted")
			}
		})
	}
}
