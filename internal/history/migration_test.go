package history

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// assertNoPlainInDB 校验库文件字节中不含任何明文子串。
func assertNoPlainInDB(t *testing.T, path string, secrets ...[]byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取库文件失败: %v", err)
	}
	for _, sec := range secrets {
		if bytes.Contains(raw, sec) {
			t.Fatalf("库文件中泄露明文: %q", sec)
		}
	}
}

// TestStoreEncryptedRoundtrip 常规存取全程加密：Record→List/Get/GetImage/ListMeta 回读一致、
// Update 生效、库文件字节无任何明文泄漏。
func TestStoreEncryptedRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	s := openStoreWithKey(path, 100, testKey())

	img := bytes.Repeat([]byte{0x89}, 2048)
	s.Record(&Item{Kind: KindText, Text: "机密文本 secret", Preview: "机密", Hash: "h1",
		SourceApp: "com.apple.finder", SourceName: "访达"})
	s.Record(&Item{Kind: KindImage, ImageData: img, ImageW: 100, ImageH: 80, Preview: "图片", Hash: "h2"})

	items := s.List(10)
	if len(items) != 2 {
		s.Close()
		t.Fatalf("应有 2 条，实际 %d", len(items))
	}
	var h1it, h2it *Item
	for i := range items {
		switch items[i].Hash {
		case "h1":
			h1it = &items[i]
		case "h2":
			h2it = &items[i]
		}
	}
	if h1it == nil || h2it == nil {
		s.Close()
		t.Fatal("List 缺少 h1/h2")
	}
	if h1it.Text != "机密文本 secret" || h1it.SourceApp != "com.apple.finder" || h1it.SourceName != "访达" {
		s.Close()
		t.Fatalf("List 文本字段回读不一致: %+v", *h1it)
	}
	if got, ok := s.Get(h1it.ID); !ok || got.Text != "机密文本 secret" {
		s.Close()
		t.Fatal("Get 回读不一致")
	}
	if img2, ok := s.GetImage(h2it.ID); !ok || !bytes.Equal(img2, img) {
		s.Close()
		t.Fatal("GetImage 回读不一致")
	}
	metas := s.ListMeta(10)
	if len(metas) != 2 {
		s.Close()
		t.Fatalf("ListMeta 应有 2 条，实际 %d", len(metas))
	}
	for _, m := range metas {
		if m.Hash == "h2" && m.ImageData != nil {
			s.Close()
			t.Fatal("ListMeta 不应含 image 二进制")
		}
	}

	s.Update(h1it.ID, "新预览", "新文本", "A")
	if got, _ := s.Get(h1it.ID); got.Text != "新文本" || got.Preview != "新预览" || got.PinKey != "A" {
		s.Close()
		t.Fatal("Update 回读不一致")
	}

	assertNoPlainInDB(t, path, []byte("机密文本 secret"), []byte("com.apple.finder"),
		[]byte("新文本"), img[:64], []byte("访达"))
	s.Close()
}

// TestPlaintextMigration 旧明文库首启自动迁移：明文行逐行加密、字段解密正确、无明文残留、
// enc_rows/enc_vac 标记写入；且旧密文行在新一轮迁移中幂等跳过（崩溃续跑语义）。
func TestPlaintextMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	img := bytes.Repeat([]byte{0x89}, 1024)

	// 1) 伪造旧版明文库：明文行 + 撤销加密标记
	s := openStoreWithKey(path, 100, testKey())
	if _, err := s.db.Exec(`INSERT INTO items (kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, copy_count, source_app, source_name, created_at, updated_at)
		VALUES (0, '旧明文文本', ?, 10, 20, '/tmp/a.png', ?, 0, '旧预览', 'h1', 1, 'com.apple.notes', '备忘录', 1, 1)`, img, "/tmp/a.png\n/tmp/b.png"); err != nil {
		s.Close()
		t.Fatalf("插入 h1 失败: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO items (kind, text, img_w, img_h, file_size, preview, hash, copy_count, source_app, source_name, created_at, updated_at)
		VALUES (1, NULL, 0, 0, 0, '仅图片', 'h2', 1, 'com.app', 'App', 2, 2)`); err != nil {
		s.Close()
		t.Fatalf("插入 h2 失败: %v", err)
	}
	s.db.Exec(`DELETE FROM meta`) // 撤销全部加密标记（enc_rows/enc_vac），模拟旧明文库首启
	s.Close()

	// 2) 重开触发迁移，逐字段校验解密正确
	s2 := openStoreWithKey(path, 100, testKey())
	var textOK, imgOK bool
	for _, it := range s2.List(10) {
		switch it.Hash {
		case "h1":
			textOK = it.Text == "旧明文文本" && it.Preview == "旧预览" && it.FilePath == "/tmp/a.png" &&
				len(it.Files) == 2 && it.Files[1] == "/tmp/b.png" &&
				it.SourceApp == "com.apple.notes" && it.SourceName == "备忘录"
		case "h2":
			imgOK = it.Text == "" && it.SourceName == "App"
		}
	}
	if !textOK || !imgOK {
		s2.Close()
		t.Fatalf("迁移后字段解密不一致 textOK=%v imgOK=%v", textOK, imgOK)
	}
	if s2.metaGet("enc_rows") != "1" || s2.metaGet("enc_vac") != "1" {
		s2.Close()
		t.Fatal("迁移后 enc_rows/enc_vac 标记缺失")
	}
	assertNoPlainInDB(t, path, []byte("旧明文文本"), []byte("com.apple.notes"),
		[]byte("/tmp/b.png"), img[:64])
	s2.Close()

	// 3) 幂等重开：enc 已标记不重复迁移，数据不变
	s3 := openStoreWithKey(path, 100, testKey())
	if n := len(s3.List(10)); n != 2 {
		s3.Close()
		t.Fatalf("二次打开应有 2 条，实际 %d", n)
	}

	// 4) 续跑语义：迁移后再混入明文行并撤销标记 → 重开仅加密新行，旧密文行跳过
	s3.db.Exec(`INSERT INTO items (kind, text, img_w, img_h, preview, hash, file_size, copy_count, created_at, updated_at)
		VALUES (0, '迁移后再来的明文', 0, 0, '新明文', 'h3', 0, 1, 3, 3)`)
	s3.db.Exec(`DELETE FROM meta`)
	s3.Close()

	s4 := openStoreWithKey(path, 100, testKey())
	defer s4.Close()
	found := false
	for _, it := range s4.List(10) {
		if it.Hash == "h3" && it.Text == "迁移后再来的明文" {
			found = true
		}
	}
	if !found {
		t.Fatal("续跑明文行未正确加密读回")
	}
}
