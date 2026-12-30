package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestLiveConfigAtomic(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hajimi.toml")
	write := func(text string) {
		if e := os.WriteFile(file+".tmp", []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Rename(file+".tmp", file); e != nil {
			t.Fatal(e)
		}
	}
	base := "owner_qq=[7]\nmanaged_groups=true\nallowed_groups=[0]\n"
	values := func(n int) string {
		return fmt.Sprintf("debounce_text_ms=%d\ndebounce_media_ms=%d\nshort_bubble_qq=[%d]\n", n, n*2, n)
	}
	write(base + values(20))
	cfg, e := LoadConfig(file)
	if e != nil {
		t.Fatal(e)
	}
	manager, e := cfg.OpenSessionManager()
	if e != nil {
		t.Fatal(e)
	}
	old := manager.config.Live()
	write(base + values(40))
	fresh := manager.config.Live()
	if old.DebounceTextMS != 20 || fresh.DebounceTextMS != 40 || !slices.Equal(fresh.ShortQQ, []int64{40}) {
		t.Fatal("旧快照被污染或新配置未生效")
	}
	for _, bad := range []string{"x=[", base + values(-1), base + values(50) + "[features]\nexternal_images=true", base + values(50) + "[deepseek]\napi_key='do-not-log'", base + values(50) + "[deepseek]\napi_base='https://invalid.example/'", base + values(50) + "[proactive_reply]\nenabled=true", values(50)} {
		write(bad)
		if manager.config.Live() != fresh {
			t.Fatal("非白名单配置意外生效")
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for j := 0; j < 100; j++ {
				v := manager.config.Live()
				if v.DebounceTextMS*2 != v.DebounceMediaMS || !slices.Equal(v.OwnerQQ, []int64{7}) || v.Features.ExternalImages {
					t.Error("读取了不一致快照")
					return
				}
			}
		})
	}
	for i := 50; i <= 60; i++ {
		write(base + values(i))
		_ = manager.config.Live()
	}
	wg.Wait()
	if manager.config.Live().DebounceTextMS != 60 {
		t.Fatal("错误配置后未恢复")
	}
	write("owner_qq=[9]\nmanaged_groups=true\nallowed_groups=[42]\nfull_access_qq=[10]\nallowed_users=[11]\nignored_users=[12]\n" + values(70) + "[features]\napprovals=true\nowner_invites=true\n")
	mixed := manager.config.Live()
	if mixed.DebounceTextMS != 70 || mixed.DebounceMediaMS != 140 || !slices.Equal(mixed.OwnerQQ, []int64{7}) ||
		!slices.Equal(mixed.AllowedGroups, []int64{0}) || len(mixed.AllowedUsers)+len(mixed.FullAccessQQ)+len(mixed.IgnoredUsers) != 0 ||
		mixed.Features.Approvals || mixed.Features.OwnerInvites {
		t.Fatal("混合更新时未保留权限或节奏未生效")
	}
	write("owner_qq=[9]\nmanaged_groups=true\nallowed_groups=[42]\n" + values(-1))
	if manager.config.Live() != mixed {
		t.Fatal("无效节奏修改污染了之前的快照")
	}
}
