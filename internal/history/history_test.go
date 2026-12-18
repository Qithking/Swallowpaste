// history.go Store 全功能测试（内存 SQLite，newTestStore 辅助建库）：
// 覆盖记录去重与时间戳刷新、列表排序与条数裁剪（保留置顶）、ListMeta/List 分离、
// 删除清空（保留置顶）、条目更新与置顶键、图片按需存取、多文件往返。
package history

import (
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// newTestStore 用临时文件库 + 固定测试密钥建库（注入密钥绕过系统密码管理，全程加密路径）。
func newTestStore(t *testing.T, max int) *Store {
	t.Helper()
	return openStoreWithKey(filepath.Join(t.TempDir(), "test.db"), max, testKey())
}

func TestRecordAndList(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	item := &Item{
		Kind:    KindText,
		Text:    "hello world",
		Preview: "hello world",
		Hash:    "hash1",
	}
	id, err := s.Record(item)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero ID")
	}

	items := s.List(200)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].Text != "hello world" {
		t.Errorf("expected 'hello world', got %q", items[0].Text)
	}
	if items[0].CopyCount != 1 {
		t.Errorf("expected copy_count=1, got %d", items[0].CopyCount)
	}
}

func TestRecordDedup(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	item := &Item{
		Kind:    KindText,
		Text:    "duplicate text",
		Preview: "duplicate text",
		Hash:    "same-hash",
	}
	s.Record(item)
	s.Record(item)

	items := s.List(200)
	if len(items) != 1 {
		t.Fatalf("dedup: expected 1 item, got %d", len(items))
	}
	if items[0].CopyCount != 2 {
		t.Errorf("dedup: expected copy_count=2, got %d", items[0].CopyCount)
	}
}

func TestRecordUpdatesTimestamp(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	item := &Item{
		Kind:    KindText,
		Text:    "timestamp test",
		Preview: "timestamp test",
		Hash:    "ts-hash",
	}
	s.Record(item)

	// 再次记录
	s.Record(item)

	items := s.List(200)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	// updated_at 应 >= created_at
	if items[0].UpdatedAt < items[0].CreatedAt {
		t.Errorf("updated_at (%d) < created_at (%d)", items[0].UpdatedAt, items[0].CreatedAt)
	}
}

// TestListMetaCache（P5-6.1）：ListMeta 缓存命中与写操作失效——写后置脏、重查重建并反映新数据。
func TestListMetaCache(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	s.Record(&Item{Kind: KindText, Text: "cache-a", Preview: "cache-a", Hash: "mc-hash-1", CreatedAt: 1000, UpdatedAt: 1000})
	s.Record(&Item{Kind: KindText, Text: "cache-b", Preview: "cache-b", Hash: "mc-hash-2", CreatedAt: 2000, UpdatedAt: 2000})

	first := s.ListMeta(200)
	if len(first) != 2 {
		t.Fatalf("应有 2 条，got %d", len(first))
	}
	if s.metaDirty {
		t.Fatal("首次查询后缓存应干净")
	}

	// 二次查询命中缓存：内容一致
	second := s.ListMeta(200)
	if len(second) != len(first) || second[0].ID != first[0].ID || second[0].Text != first[0].Text {
		t.Fatal("二次查询应命中缓存且内容一致")
	}
	if s.metaDirty {
		t.Fatal("读操作不应置脏")
	}

	// 写操作置脏，重查反映新数据并重建干净缓存
	s.Touch(first[0].ID)
	if !s.metaDirty {
		t.Fatal("写操作后应置脏")
	}
	third := s.ListMeta(200)
	if third[0].CopyCount != first[0].CopyCount+1 {
		t.Fatalf("重查应反映 copy_count 加一: got %d", third[0].CopyCount)
	}
	if s.metaDirty {
		t.Fatal("重查后缓存应重建干净")
	}
}

// TestTouchRefreshesTimeAndCount 验证「重新复制」语义：Touch 刷新 updated_at、copy_count 加一、条目排到最前、来源字段不变。
func TestTouchRefreshesTimeAndCount(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	first := &Item{
		Kind:       KindText,
		Text:       "first",
		Preview:    "first",
		Hash:       "touch-hash-1",
		SourceApp:  "com.example.first",
		SourceName: "第一个应用",
		// 显式时间戳：两条记录若落在同一毫秒，排序不稳定（测试不可靠）
		CreatedAt: 1000,
		UpdatedAt: 1000,
	}
	s.Record(first)
	s.Record(&Item{
		Kind:      KindText,
		Text:      "second",
		Preview:   "second",
		Hash:      "touch-hash-2",
		CreatedAt: 2000,
		UpdatedAt: 2000,
	})

	items := s.List(200)
	if len(items) != 2 {
		t.Fatalf("应有 2 条，got %d", len(items))
	}
	if items[0].Text != "second" {
		t.Fatalf("最新条目应在最前，got %q", items[0].Text)
	}
	target := items[1]

	s.Touch(target.ID)

	items = s.List(200)
	if items[0].ID != target.ID {
		t.Fatalf("Touch 后条目应排到最前，got id %d", items[0].ID)
	}
	if items[0].CopyCount != target.CopyCount+1 {
		t.Fatalf("copy_count 应为 %d，got %d", target.CopyCount+1, items[0].CopyCount)
	}
	if items[0].UpdatedAt < target.UpdatedAt {
		t.Fatalf("updated_at 应刷新，got %d < %d", items[0].UpdatedAt, target.UpdatedAt)
	}
	if items[0].SourceApp != "com.example.first" || items[0].SourceName != "第一个应用" {
		t.Fatalf("来源应保持不变，got %q / %q", items[0].SourceApp, items[0].SourceName)
	}
}

func TestListOrdering(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	// 按顺序插入带不同时间戳的条目
	for i := 0; i < 5; i++ {
		s.Record(&Item{
			Kind:      KindText,
			Text:      "item",
			Preview:   "item",
			Hash:      "hash" + string(rune('A'+i)),
			CreatedAt: int64(i+1) * 1000,
			UpdatedAt: int64(i+1) * 1000,
		})
	}

	items := s.List(200)
	if len(items) != 5 {
		t.Fatalf("expected 5 items, got %d", len(items))
	}
	// 最新在前
	if items[0].Hash != "hashE" {
		t.Errorf("expected first item hash=hashE, got %q", items[0].Hash)
	}
	if items[4].Hash != "hashA" {
		t.Errorf("expected last item hash=hashA, got %q", items[4].Hash)
	}
}

func TestListLimit(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	for i := 0; i < 10; i++ {
		s.Record(&Item{
			Kind:    KindText,
			Text:    "item",
			Preview: "item",
			Hash:    "hash" + string(rune('A'+i)),
		})
	}

	items := s.List(3)
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
}

func TestDelete(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{
		Kind:    KindText,
		Text:    "to delete",
		Preview: "to delete",
		Hash:    "del-hash",
	})

	s.Delete(id)

	items := s.List(200)
	if len(items) != 0 {
		t.Fatalf("expected 0 items after delete, got %d", len(items))
	}
}

func TestGet(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{
		Kind:    KindText,
		Text:    "get me",
		Preview: "get me",
		Hash:    "get-hash",
	})

	it, ok := s.Get(id)
	if !ok {
		t.Fatal("expected item to exist")
	}
	if it.Text != "get me" {
		t.Errorf("expected 'get me', got %q", it.Text)
	}

	_, ok = s.Get(99999)
	if ok {
		t.Fatal("expected non-existent item to return false")
	}
}

func TestTogglePin(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{
		Kind:    KindText,
		Text:    "pin me",
		Preview: "pin me",
		Hash:    "pin-hash",
	})

	// 置顶
	s.TogglePin(id)
	it, _ := s.Get(id)
	if !it.Pinned {
		t.Fatal("expected item to be pinned")
	}

	// 取消置顶
	s.TogglePin(id)
	it, _ = s.Get(id)
	if it.Pinned {
		t.Fatal("expected item to be unpinned")
	}
}

func TestSetPinKey(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "h1"})
	s.TogglePin(id)

	// 设置自定义键
	s.SetPinKey(id, "A")
	it, _ := s.Get(id)
	if it.PinKey != "A" {
		t.Fatalf("expected PinKey A, got %q", it.PinKey)
	}

	// 清除
	s.SetPinKey(id, "")
	it, _ = s.Get(id)
	if it.PinKey != "" {
		t.Fatalf("expected empty PinKey, got %q", it.PinKey)
	}
}

func TestListPinKey(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "h1"})
	s.TogglePin(id)
	s.SetPinKey(id, "B")

	items := s.List(200)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].PinKey != "B" {
		t.Fatalf("expected PinKey B, got %q", items[0].PinKey)
	}
}

func TestListPinnedFirst(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	// 插入 3 条
	id1, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "h1"})
	s.Record(&Item{Kind: KindText, Text: "b", Preview: "b", Hash: "h2"})
	s.Record(&Item{Kind: KindText, Text: "c", Preview: "c", Hash: "h3"})

	// 置顶最早一条
	s.TogglePin(id1)

	items := s.List(200)
	// 置顶条目应排最前（尽管最旧）
	if items[0].Hash != "h1" {
		t.Errorf("expected pinned item first, got %q", items[0].Hash)
	}
}

func TestClear(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id1, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "h1"})
	s.Record(&Item{Kind: KindText, Text: "b", Preview: "b", Hash: "h2"})

	// 置顶一条
	s.TogglePin(id1)

	s.Clear()

	items := s.List(200)
	if len(items) != 1 {
		t.Fatalf("expected 1 pinned item after clear, got %d", len(items))
	}
	if items[0].Hash != "h1" {
		t.Errorf("expected pinned item to survive clear, got %q", items[0].Hash)
	}
}

func TestClearAll(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id1, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "h1"})
	s.Record(&Item{Kind: KindText, Text: "b", Preview: "b", Hash: "h2"})
	s.TogglePin(id1)

	s.ClearAll()

	items := s.List(200)
	if len(items) != 0 {
		t.Fatalf("expected 0 items after clear all, got %d", len(items))
	}
}

// TestClearOlderThan 验证退出清理语义：只删早于截止时间的未置顶条目，置顶与较新的保留。
func TestClearOlderThan(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id1, _ := s.Record(&Item{
		Kind: KindText, Text: "old pinned", Preview: "old pinned", Hash: "h1",
		UpdatedAt: 1000,
	})
	s.Record(&Item{Kind: KindText, Text: "old", Preview: "old", Hash: "h2", UpdatedAt: 2000})
	s.Record(&Item{Kind: KindText, Text: "new", Preview: "new", Hash: "h3", UpdatedAt: 9000})
	s.TogglePin(id1)

	// 截止时间 5000：h2（2000，未置顶）应被删，h1（置顶）与 h3（较新）保留
	n, err := s.ClearOlderThan(5000)
	if err != nil {
		t.Fatalf("ClearOlderThan: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 deleted, got %d", n)
	}
	items := s.List(200)
	if len(items) != 2 {
		t.Fatalf("expected 2 items after ClearOlderThan, got %d", len(items))
	}
	for _, it := range items {
		if it.Hash == "h2" {
			t.Fatal("old unpinned item should have been deleted")
		}
	}
}

func TestTrimExcess(t *testing.T) {
	s := newTestStore(t, 3) // only keep 3 unpinned
	defer s.Close()

	for i := 0; i < 5; i++ {
		s.Record(&Item{
			Kind:      KindText,
			Text:      "item",
			Preview:   "item",
			Hash:      "hash" + string(rune('A'+i)),
			CreatedAt: int64(i+1) * 1000,
			UpdatedAt: int64(i+1) * 1000,
		})
	}

	items := s.List(200)
	// 只保留最近 3 条（C、D、E）
	if len(items) != 3 {
		t.Fatalf("expected 3 items after trim, got %d", len(items))
	}
	hashes := []string{items[0].Hash, items[1].Hash, items[2].Hash}
	for _, h := range []string{"hashC", "hashD", "hashE"} {
		found := false
		for _, hh := range hashes {
			if hh == h {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected %q in results, got %v", h, hashes)
		}
	}
}

func TestTrimKeepsPinned(t *testing.T) {
	s := newTestStore(t, 2) // keep 2 unpinned
	defer s.Close()

	// 插入并置顶第一条
	id1, _ := s.Record(&Item{Kind: KindText, Text: "pinned", Preview: "pinned", Hash: "h1"})
	s.TogglePin(id1)

	// 再插入 4 条未置顶——只保留 2 条
	for i := 0; i < 4; i++ {
		s.Record(&Item{
			Kind:    KindText,
			Text:    "item",
			Preview: "item",
			Hash:    "hash" + string(rune('A'+i)),
		})
	}

	items := s.List(200)
	// 1 pinned + 2 unpinned = 3
	if len(items) != 3 {
		t.Fatalf("expected 3 items (1 pinned + 2 unpinned), got %d", len(items))
	}
	// 首条应为置顶
	if !items[0].Pinned {
		t.Error("expected first item to be pinned")
	}
}

// TestUpdate 验证条目编辑器的 Update（§8）：更新标题、内容与置顶键后查询应反映新值。
func TestUpdate(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{Kind: KindText, Text: "原始内容", Preview: "原始标题", Hash: "upd-hash"})
	s.TogglePin(id)

	// 更新标题、内容与置顶键
	s.Update(id, "编辑后标题", "编辑后内容", "C")

	it, ok := s.Get(id)
	if !ok {
		t.Fatal("expected item to exist after update")
	}
	if it.Preview != "编辑后标题" {
		t.Errorf("expected preview '编辑后标题', got %q", it.Preview)
	}
	if it.Text != "编辑后内容" {
		t.Errorf("expected text '编辑后内容', got %q", it.Text)
	}
	if it.PinKey != "C" {
		t.Errorf("expected PinKey 'C', got %q", it.PinKey)
	}
}

// TestUpdateClearPinKey 验证 Update 清除置顶键（空串）。
func TestUpdateClearPinKey(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	id, _ := s.Record(&Item{Kind: KindText, Text: "a", Preview: "a", Hash: "clr-hash"})
	s.TogglePin(id)
	s.SetPinKey(id, "A")

	// 用空串清除
	s.Update(id, "新标题", "新内容", "")

	it, _ := s.Get(id)
	if it.PinKey != "" {
		t.Fatalf("expected empty PinKey, got %q", it.PinKey)
	}
}

// TestListMetaNoImageData 验证 ListMeta 不含 image 二进制（仅宽高占位），列表渲染不再全量载入图片。
func TestListMetaNoImageData(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	s.Record(&Item{Kind: KindImage, ImageData: []byte("fake-png-bytes"), ImageW: 512, ImageH: 256, Preview: "img", Hash: "img-hash", UpdatedAt: 1000})
	s.Record(&Item{Kind: KindText, Text: "t1", Preview: "t1", Hash: "t1-hash", UpdatedAt: 2000})

	items := s.ListMeta(200)
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}

	foundImg := false
	for _, it := range items {
		if it.Kind == KindImage {
			foundImg = true
			if len(it.ImageData) != 0 {
				t.Errorf("ListMeta 不应包含图片二进制, got %d bytes", len(it.ImageData))
			}
			if it.ImageW != 512 || it.ImageH != 256 {
				t.Errorf("ImageW/H = %d/%d, want 512/256（占位渲染依赖）", it.ImageW, it.ImageH)
			}
		}
		// 列表渲染依赖的元数据仍需完整
		if it.ID == 0 || it.Hash == "" || it.CreatedAt == 0 || it.UpdatedAt == 0 {
			t.Errorf("ListMeta 元数据缺失: %+v", it)
		}
	}
	if !foundImg {
		t.Fatal("expected image item in results")
	}

	// 排序与 List 一致：最近更新在前
	if items[0].Hash != "t1-hash" {
		t.Errorf("expected latest first, got %q", items[0].Hash)
	}
}

// TestGetImage 验证 GetImage 仅按需加载单条图片二进制。
func TestGetImage(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	imgID, _ := s.Record(&Item{Kind: KindImage, ImageData: []byte("png-payload"), ImageW: 10, ImageH: 10, Preview: "img", Hash: "img-2"})

	data, ok := s.GetImage(imgID)
	if !ok {
		t.Fatal("expected image data for image item")
	}
	if string(data) != "png-payload" {
		t.Errorf("GetImage = %q, want png-payload", data)
	}

	// 文本条目无图片
	tID, _ := s.Record(&Item{Kind: KindText, Text: "t", Preview: "t", Hash: "t-2"})
	if data, ok := s.GetImage(tID); ok || len(data) != 0 {
		t.Errorf("text item GetImage = (%q, %v), want (empty, false)", data, ok)
	}

	// 不存在的 ID
	if _, ok := s.GetImage(99999); ok {
		t.Error("expected non-existent id to return false")
	}
}
func TestRecordMultiFiles(t *testing.T) {
	s := newTestStore(t, 200)
	defer s.Close()

	paths := []string{"/tmp/a.svg", "/tmp/b.png", "/tmp/c.txt"}
	id, err := s.Record(&Item{
		Kind:     KindFile,
		FilePath: paths[0],
		Files:    paths,
		Preview:  "3 个文件",
		Hash:     "multi-hash",
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	it, ok := s.Get(id)
	if !ok {
		t.Fatal("expected item to exist")
	}
	if it.FilePath != paths[0] {
		t.Errorf("FilePath = %q, want %q", it.FilePath, paths[0])
	}
	if len(it.Files) != 3 {
		t.Fatalf("len(Files) = %d, want 3", len(it.Files))
	}
	for i, p := range paths {
		if it.Files[i] != p {
			t.Errorf("Files[%d] = %q, want %q", i, it.Files[i], p)
		}
	}

	// List 同样回读多文件
	items := s.List(200)
	if len(items) != 1 || len(items[0].Files) != 3 {
		t.Errorf("List should return the multi-file item, got %+v", items)
	}

	// Paths() 统一取全部路径：多文件取 Files
	if got := it.Paths(); len(got) != 3 || got[0] != paths[0] {
		t.Errorf("Paths() = %v, want %v", got, paths)
	}

	// 单文件旧数据（仅 FilePath，无 Files）回退 [FilePath]
	sid, _ := s.Record(&Item{Kind: KindFile, FilePath: "/tmp/only.txt", Preview: "only.txt", Hash: "single-hash"})
	single, _ := s.Get(sid)
	if got := single.Paths(); len(got) != 1 || got[0] != "/tmp/only.txt" {
		t.Errorf("single Paths() = %v, want [/tmp/only.txt]", got)
	}
}
