package history

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 本文件补齐此前零覆盖/低覆盖的纯逻辑函数、Store 批量操作与打开降级链分支。

func TestItemPathsNilWhenNoFile(t *testing.T) {
	var empty Item
	if got := empty.Paths(); got != nil {
		t.Fatalf("空条目 Paths() 应为 nil，got %v", got)
	}
	if got := (Item{Kind: KindText, Text: "x"}).Paths(); got != nil {
		t.Fatalf("文本条目 Paths() 应为 nil，got %v", got)
	}
}

func TestIsMixed(t *testing.T) {
	cases := []struct {
		name string
		it   Item
		want bool
	}{
		{"文本+文件混合", Item{Kind: KindFile, Text: "伴随文本", Files: []string{"/tmp/a"}}, true},
		{"仅 FilePath 也算混合", Item{Kind: KindFile, Text: "t", FilePath: "/tmp/a"}, true},
		{"纯文件非混合", Item{Kind: KindFile, Files: []string{"/tmp/a"}}, false},
		{"有文本无路径非混合", Item{Kind: KindFile, Text: "t"}, false},
		{"文本条目非混合", Item{Kind: KindText, Text: "t", Files: []string{"/tmp/a"}}, false},
		{"空条目非混合", Item{}, false},
	}
	for _, c := range cases {
		if got := c.it.IsMixed(); got != c.want {
			t.Errorf("%s: IsMixed() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAddWarnKeepsEarliest(t *testing.T) {
	if got := addWarn("", "后发"); got != "后发" {
		t.Fatalf("空 base 应取 add，got %q", got)
	}
	if got := addWarn("先发", "后发"); got != "先发" {
		t.Fatalf("非空 base 应保留最早告警，got %q", got)
	}
}

func TestPlaceholdersAndIDArgs(t *testing.T) {
	for _, n := range []int{-2, 0} {
		if got := placeholders(n); got != "" {
			t.Fatalf("placeholders(%d) = %q, want 空串", n, got)
		}
	}
	if got := placeholders(1); got != "?" {
		t.Fatalf("placeholders(1) = %q", got)
	}
	if got := placeholders(4); got != "?,?,?,?" {
		t.Fatalf("placeholders(4) = %q", got)
	}
	args := idArgs([]int64{7, 8, 9})
	if len(args) != 3 || args[0] != int64(7) || args[2] != int64(9) {
		t.Fatalf("idArgs = %v", args)
	}
	if got := idArgs(nil); len(got) != 0 {
		t.Fatalf("idArgs(nil) 长度应为 0，got %v", got)
	}
}

// TestBatchOpsEmptySliceNoopEvenWithoutDB 空切片在加锁/触库前返回，即使底层 db 为 nil 也不 panic。
func TestBatchOpsEmptySliceNoopEvenWithoutDB(t *testing.T) {
	var s Store
	if err := s.DeleteMany(nil); err != nil {
		t.Fatalf("DeleteMany(nil) = %v", err)
	}
	if err := s.SetPinnedMany([]int64{}, true); err != nil {
		t.Fatalf("SetPinnedMany(空) = %v", err)
	}
}

func TestDeleteManyByID(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	ids := make([]int64, 0, 4)
	for i, h := range []string{"dm-1", "dm-2", "dm-3", "dm-4"} {
		id, _ := s.Record(&Item{Kind: KindText, Text: h, Preview: h, Hash: h, UpdatedAt: int64(i + 1)})
		ids = append(ids, id)
	}
	if err := s.DeleteMany(ids[:2]); err != nil {
		t.Fatalf("DeleteMany: %v", err)
	}
	items := s.List(200)
	if len(items) != 2 {
		t.Fatalf("删除 2 条后应剩 2 条，got %d", len(items))
	}
	for _, it := range items {
		if it.Hash == "dm-1" || it.Hash == "dm-2" {
			t.Fatalf("已删条目仍存在: %q", it.Hash)
		}
	}
	// 删除不存在的 ID 不报错
	if err := s.DeleteMany([]int64{999999}); err != nil {
		t.Fatalf("删除不存在 ID 不应报错: %v", err)
	}
}

func TestSetPinnedMany(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	var ids []int64
	for i, h := range []string{"pm-1", "pm-2", "pm-3"} {
		id, _ := s.Record(&Item{Kind: KindText, Text: h, Preview: h, Hash: h, UpdatedAt: int64(i + 1)})
		ids = append(ids, id)
	}
	if err := s.SetPinnedMany(ids[:2], true); err != nil {
		t.Fatalf("SetPinnedMany(true): %v", err)
	}
	pinned := map[int64]bool{}
	for _, it := range s.List(200) {
		pinned[it.ID] = it.Pinned
	}
	if !pinned[ids[0]] || !pinned[ids[1]] || pinned[ids[2]] {
		t.Fatalf("批量置顶结果不符: %v", pinned)
	}
	if err := s.SetPinnedMany(ids[:1], false); err != nil {
		t.Fatalf("SetPinnedMany(false): %v", err)
	}
	if it, _ := s.Get(ids[0]); it.Pinned {
		t.Fatal("批量取消置顶未生效")
	}
}

func TestOpenStoreAtWarningEmpty(t *testing.T) {
	s := OpenStoreAt(filepath.Join(t.TempDir(), "at.db"), 100)
	defer s.Close()
	if w := s.OpenWarning(); w != "" {
		t.Fatalf("正常打开 OpenWarning 应为空，got %q", w)
	}
}

// TestOpenStoreUserConfigDir 经注入的用户配置目录打开真实文件库（验证 OpenStore 路径拼接与目录创建）。
func TestOpenStoreUserConfigDir(t *testing.T) {
	dir := t.TempDir()
	old := userConfigDir
	t.Cleanup(func() { userConfigDir = old })
	userConfigDir = func() (string, error) { return dir, nil }

	s := OpenStore(50)
	defer s.Close()
	if w := s.OpenWarning(); w != "" {
		t.Fatalf("正常打开不应有告警，got %q", w)
	}
	if _, err := os.Stat(filepath.Join(dir, "swallowpaste", "history.db")); err != nil {
		t.Fatalf("历史库应创建于用户配置目录: %v", err)
	}
	if _, err := s.Record(&Item{Kind: KindText, Text: "x", Preview: "x", Hash: "os-1"}); err != nil {
		t.Fatalf("Record: %v", err)
	}
}

// TestOpenStoreMkdirFailFallsBackToMemory 数据目录不可创建时降级内存库并记录原因，Store 仍可用。
func TestOpenStoreMkdirFailFallsBackToMemory(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("file"), 0o644); err != nil {
		t.Fatalf("构造阻断文件失败: %v", err)
	}
	old := userConfigDir
	t.Cleanup(func() { userConfigDir = old })
	userConfigDir = func() (string, error) { return blocker, nil }

	s := OpenStore(50)
	defer s.Close()
	if w := s.OpenWarning(); !strings.Contains(w, "创建数据目录失败") {
		t.Fatalf("应记录降级原因，got %q", w)
	}
	if _, err := s.Record(&Item{Kind: KindText, Text: "mem", Preview: "mem", Hash: "os-2"}); err != nil {
		t.Fatalf("降级内存库应可写入: %v", err)
	}
	if n := len(s.List(10)); n != 1 {
		t.Fatalf("降级内存库应可读回，got %d 条", n)
	}
}

// TestOpenStoreInvalidKeyFallsBackToMemory 注入非法长度密钥：换随机密钥、转内存库并记告警，功能可用。
func TestOpenStoreInvalidKeyFallsBackToMemory(t *testing.T) {
	s := openStoreWithKeyWarn(filepath.Join(t.TempDir(), "k.db"), 100, []byte{0x01}, "")
	defer s.Close()
	if w := s.OpenWarning(); !strings.Contains(w, "密钥无效") {
		t.Fatalf("应记录密钥无效告警，got %q", w)
	}
	if _, err := s.Record(&Item{Kind: KindText, Text: "x", Preview: "x", Hash: "ik-1"}); err != nil {
		t.Fatalf("随机密钥内存库应可写入: %v", err)
	}
}

// TestOpenStoreAtWarnPresetWarning 预置告警原样保留（addWarn 最早优先）。
func TestOpenStoreAtWarnPresetWarning(t *testing.T) {
	s := openStoreAtWarn(":memory:", 10, "预置告警")
	defer s.Close()
	if got := s.OpenWarning(); got != "预置告警" {
		t.Fatalf("OpenWarning = %q", got)
	}
}

func TestOpenMemDBUsable(t *testing.T) {
	db := openMemDB()
	if db == nil {
		t.Fatal("openMemDB 不应返回 nil")
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		t.Fatalf("内存库应可用: %v", err)
	}
}

func TestMigrateNilDBGuards(t *testing.T) {
	var s Store
	if err := s.migrate(); err == nil {
		t.Fatal("db 为 nil 时 migrate 应返回错误")
	}
}

func TestMigrateClosedDBFails(t *testing.T) {
	s := newTestStore(t, 10)
	s.Close()
	if err := s.migrate(); err == nil {
		t.Fatal("库已关闭时 migrate 应返回错误")
	}
}

func TestMetaGetMissing(t *testing.T) {
	s := newTestStore(t, 10)
	defer s.Close()
	if got := s.metaGet("no-such-key"); got != "" {
		t.Fatalf("不存在的 meta 键应返回空串，got %q", got)
	}
}

func TestMetaSetSuccess(t *testing.T) {
	s := newTestStore(t, 10)
	defer s.Close()
	s.metaSet("mk", "mv")
	if got := s.metaGet("mk"); got != "mv" {
		t.Fatalf("metaSet 后读回应一致，got %q", got)
	}
	// 覆盖写
	s.metaSet("mk", "mv2")
	if got := s.metaGet("mk"); got != "mv2" {
		t.Fatalf("metaSet 覆盖后读回应一致，got %q", got)
	}
}

// TestMetaSetRetryExhaustion 库关闭后重试 3 次仍失败：静默兜底仅记日志，不 panic。
func TestMetaSetRetryExhaustion(t *testing.T) {
	s := newTestStore(t, 10)
	s.Close()
	s.metaSet("k", "v") // 期望不 panic；内部会重试并打日志
}

func TestEncryptMigrateQueryErrorSilent(t *testing.T) {
	s := newTestStore(t, 10)
	s.Close()
	s.encryptMigrate() // Query 失败应直接 return，不 panic
}

func TestEncDecHelpersRoundtrip(t *testing.T) {
	s := newTestStore(t, 10)
	defer s.Close()

	// 空输入加密结果为 nil 或零长切片（入库等价 NULL）
	if got := s.encStr(""); got != nil {
		if b, ok := got.([]byte); !ok || len(b) != 0 {
			t.Fatalf("空字符串加密应为 NULL/零长，got %#v", got)
		}
	}
	ct := s.encStr("明文")
	if ct == nil {
		t.Fatal("非空字符串加密不应为 NULL")
	}
	if got := s.decStr(ct.([]byte)); got != "明文" {
		t.Fatalf("decStr 往返不一致，got %q", got)
	}
	if got := s.decStr(nil); got != "" {
		t.Fatalf("decStr(nil) 应为空串，got %q", got)
	}
	// 非法密文：解密失败返回零值（不泄露内容）
	if got := s.decStr([]byte("not-a-ciphertext")); got != "" {
		t.Fatalf("非法密文 decStr 应返回空串，got %q", got)
	}

	bct := s.encBytes([]byte{0x01, 0x02, 0x03})
	if bct == nil {
		t.Fatal("二进制加密不应为 NULL")
	}
	if got := s.decBytes(bct.([]byte)); !bytes.Equal(got, []byte{0x01, 0x02, 0x03}) {
		t.Fatalf("decBytes 往返不一致，got %v", got)
	}
	if got := s.decBytes([]byte("junk")); got != nil {
		t.Fatalf("非法密文 decBytes 应返回 nil，got %v", got)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := firstNonEmpty(nil, []byte{}, []byte("a"), []byte("b")); string(got) != "a" {
		t.Fatalf("应取首个非空，got %q", got)
	}
	if got := firstNonEmpty(nil, nil); got != nil {
		t.Fatalf("全空应返回 nil，got %v", got)
	}
}

func TestIsValidIdentifier(t *testing.T) {
	valid := []string{"items", "_x9", "A1_b"}
	invalid := []string{"", "a b", "a-b", "items;", "表", "a.b"}
	for _, s := range valid {
		if !isValidIdentifier(s) {
			t.Errorf("%q 应为合法标识符", s)
		}
	}
	for _, s := range invalid {
		if isValidIdentifier(s) {
			t.Errorf("%q 应为非法标识符", s)
		}
	}
}

func TestHasColumnInvalidTable(t *testing.T) {
	s := newTestStore(t, 10)
	defer s.Close()
	if s.hasColumn("bad table", "pin_key") {
		t.Fatal("非法表名应返回 false（防 PRAGMA 注入白名单）")
	}
	if !s.hasColumn("items", "pin_key") {
		t.Fatal("已存在列应返回 true")
	}
	if s.hasColumn("items", "no_such_col") {
		t.Fatal("不存在列应返回 false")
	}
}

// TestRecordSensitiveFlagAndExplicitTimestamps 敏感标记与显式时间戳原样落库并回读。
func TestRecordSensitiveFlagAndExplicitTimestamps(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, err := s.Record(&Item{Kind: KindText, Text: "sens", Preview: "sens", Hash: "sen-1",
		Sensitive: true, CreatedAt: 111, UpdatedAt: 222})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	it, ok := s.Get(id)
	if !ok || !it.Sensitive {
		t.Fatalf("Sensitive 应回读为 true: %+v", it)
	}
	if it.CreatedAt != 111 || it.UpdatedAt != 222 {
		t.Fatalf("显式时间戳应保留，got %d/%d", it.CreatedAt, it.UpdatedAt)
	}
	meta := s.ListMeta(10)[0]
	if !meta.Sensitive {
		t.Fatal("ListMeta 也应回读 Sensitive")
	}
}

// TestListMetaLimitChangeRebuilds 不同 limit 命中不同缓存键，需重建且结果正确。
func TestListMetaLimitChangeRebuilds(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()
	for i, h := range []string{"lm-1", "lm-2", "lm-3"} {
		s.Record(&Item{Kind: KindText, Text: h, Preview: h, Hash: h, UpdatedAt: int64(i + 1)})
	}
	if got := s.ListMeta(2); len(got) != 2 {
		t.Fatalf("ListMeta(2) 应返回 2 条，got %d", len(got))
	}
	if got := s.ListMeta(2); len(got) != 2 {
		t.Fatalf("同 limit 二次查询应命中缓存，got %d 条", len(got))
	}
	got := s.ListMeta(3)
	if len(got) != 3 {
		t.Fatalf("limit 变化后应重建返回 3 条，got %d", len(got))
	}
	if s.metaCachedLim != 3 || s.metaDirty {
		t.Fatalf("重建后缓存状态应更新为 limit=3 且干净，got lim=%d dirty=%v", s.metaCachedLim, s.metaDirty)
	}
}

func TestLoadOrCreateKeyStableInTests(t *testing.T) {
	k1 := loadOrCreateKey()
	if len(k1) != keyLen {
		t.Fatalf("测试环境应返回 %dB 共享密钥，got %v", keyLen, k1)
	}
	k2 := loadOrCreateKey()
	if !bytes.Equal(k1, k2) {
		t.Fatal("同进程多次获取应稳定一致")
	}
}

func TestKeyFilePathNoConfigDir(t *testing.T) {
	old := userConfigDir
	t.Cleanup(func() { userConfigDir = old })
	userConfigDir = func() (string, error) { return "", errors.New("no config dir") }
	if got := keyFilePath(); got != "" {
		t.Fatalf("配置目录不可用时应返回空串，got %q", got)
	}
}

// TestWriteKeyFileIfAbsentMkdirFail 配置目录不可创建时返回错误（不 panic）。
func TestWriteKeyFileIfAbsentMkdirFail(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("f"), 0o644); err != nil {
		t.Fatalf("构造阻断文件失败: %v", err)
	}
	old := userConfigDir
	t.Cleanup(func() { userConfigDir = old })
	userConfigDir = func() (string, error) { return blocker, nil }
	if err := writeKeyFileIfAbsent(testKey()); err == nil {
		t.Fatal("目录创建失败应返回错误")
	}
}

func TestCryptoErrorBranches(t *testing.T) {
	badKey := []byte("short")
	if _, err := encrypt(badKey, []byte("data")); err == nil {
		t.Fatal("非法长度密钥加密应失败")
	}
	if _, err := newGCM(badKey); err == nil {
		t.Fatal("非法长度密钥构造 GCM 应失败")
	}
	// 短于 nonce 的非空密文走长度守卫
	if _, err := decrypt(testKey(), make([]byte, 12)); err == nil {
		t.Fatal("长度不足密文应解密失败")
	}
	// 通过长度守卫但 GCM 校验失败
	if _, err := decrypt(testKey(), make([]byte, 40)); err == nil {
		t.Fatal("伪造密文应解密失败")
	}
}

// TestOpenStoreKeyUnavailableFallsBackToMemory 密钥加载返回 nil：降级内存库并记录原因。
func TestOpenStoreKeyUnavailableFallsBackToMemory(t *testing.T) {
	old := loadKeyFn
	t.Cleanup(func() { loadKeyFn = old })
	loadKeyFn = func() []byte { return nil }

	s := openStoreAtWarn(":memory:", 10, "")
	defer s.Close()
	if w := s.OpenWarning(); !strings.Contains(w, "数据库密钥不可用") {
		t.Fatalf("应记录密钥不可用告警，got %q", w)
	}
	if _, err := s.Record(&Item{Kind: KindText, Text: "x", Preview: "x", Hash: "ku-1"}); err != nil {
		t.Fatalf("降级内存库应可用: %v", err)
	}
}

// TestOpenStoreMigrateFailFallsBackToMemory 建表失败（路径父级为文件）：migrate 报错后兜底内存库并记告警。
func TestOpenStoreMigrateFailFallsBackToMemory(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("f"), 0o644); err != nil {
		t.Fatalf("构造阻断文件失败: %v", err)
	}
	s := openStoreWithKey(filepath.Join(blocker, "sub", "h.db"), 10, testKey())
	defer s.Close()
	if w := s.OpenWarning(); !strings.Contains(w, "初始化历史库失败") {
		t.Fatalf("应记录初始化失败告警，got %q", w)
	}
	if _, err := s.Record(&Item{Kind: KindText, Text: "x", Preview: "x", Hash: "mf-1"}); err != nil {
		t.Fatalf("兜底内存库应可用: %v", err)
	}
}

func TestEncBytesInvalidKeyReturnsNull(t *testing.T) {
	s := &Store{key: []byte("bad")}
	if got := s.encBytes([]byte("data")); got != nil {
		t.Fatalf("密钥非法时加密应返回 NULL（宁缺勿泄），got %#v", got)
	}
}

// TestClosedDBErrorPaths 闭库后各读路径返回零值/错误，不 panic。
func TestClosedDBErrorPaths(t *testing.T) {
	s := newTestStore(t, 10)
	s.Close()

	if _, err := s.Record(&Item{Kind: KindText, Hash: "c-1"}); err == nil {
		t.Fatal("闭库 Record 应返回错误")
	}
	if got := s.List(10); got != nil {
		t.Fatalf("闭库 List 应返回 nil，got %v", got)
	}
	if got := s.ListMeta(10); got != nil {
		t.Fatalf("闭库 ListMeta 应返回 nil，got %v", got)
	}
	if _, ok := s.GetImage(1); ok {
		t.Fatal("闭库 GetImage 应返回 false")
	}
	if s.hasColumn("items", "pin_key") {
		t.Fatal("闭库 hasColumn 应返回 false")
	}
}

// TestEncryptMigrateLargeDBAAsyncVacuum 库大于 10MB 时 VACUUM 清理走异步分支，完成后写 enc_vac 标记。
func TestEncryptMigrateLargeDBAAsyncVacuum(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.db")
	s := openStoreWithKey(path, 100, testKey())
	blob := bytes.Repeat([]byte{0x7}, 11*1024*1024)
	if _, err := s.Record(&Item{Kind: KindImage, ImageData: blob, Preview: "big", Hash: "big-1"}); err != nil {
		s.Close()
		t.Fatalf("Record: %v", err)
	}
	s.db.Exec(`DELETE FROM meta`)
	s.Close()

	s2 := openStoreWithKey(path, 100, testKey())
	defer s2.Close()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if s2.metaGet("enc_vac") == "1" {
			return // 异步分支完成
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("异步 VACUUM 分支未在期限内写入 enc_vac 标记")
}

// TestFinishEncryptVacuumBackoff D7：VACUUM 失败记录指数退避与告警，退避窗口内跳过重试，成功后复位。
func TestFinishEncryptVacuumBackoff(t *testing.T) {
	s := openStoreWithKey(filepath.Join(t.TempDir(), "vac.db"), 10, testKey())
	defer s.Close()

	s.finishEncryptVacuum(errors.New("模拟 VACUUM 失败"))
	if s.metaGet("vac_try") != "1" {
		t.Fatalf("首次失败 vac_try 应为 1，got %q", s.metaGet("vac_try"))
	}
	if next, _ := strconv.ParseInt(s.metaGet("vac_next"), 10, 64); next <= time.Now().Unix() {
		t.Fatalf("vac_next 应为未来时间，got %d", next)
	}
	if s.MigrateWarning() == "" {
		t.Fatal("失败后 MigrateWarning 应非空")
	}
	// 退避窗口内：不再执行 VACUUM（小库同步路径若执行会重写 enc_vac）
	s.metaSet("enc_vac", "0")
	s.maintainEncryption()
	if s.metaGet("enc_vac") == "1" {
		t.Fatal("退避窗口内不应执行 VACUUM")
	}
	s.finishEncryptVacuum(nil)
	if s.metaGet("enc_vac") != "1" || s.metaGet("vac_next") != "0" {
		t.Fatal("成功后应写 enc_vac 并复位退避")
	}
}
