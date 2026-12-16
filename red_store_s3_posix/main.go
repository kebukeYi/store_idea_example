package main

import (
	"fmt"
	"path"
	"strings"
)

// blob-001
type BlobID string

// obj-001
type ObjectID string

// 1
type InodeID uint64

// ========== 底层统一数据存储 ==========
type BlobStore struct {
	// < blob-001, [] >
	data map[BlobID][]byte
}

func (b *BlobStore) Put(id BlobID, content []byte) {
	b.data[id] = append([]byte(nil), content...)
}
func (b *BlobStore) Get(id BlobID) []byte {
	return b.data[id]
}

// ========== FNS：扁平命名空间 ==========
// 管对象元数据、位置索引，不管目录树;
type ObjectMeta struct {
	ObjectID ObjectID
	BlobID   BlobID
	Size     int
	FlatKey  string // 给 FNS, S3/扁平访问用的 flatKey: "data/report.txt"
}

// FNS 对象存储, 扁平管理
type FNS struct {
	byKey map[string]ObjectID // 扁平 <flatKey, ObjectID>
	byID  map[ObjectID]*ObjectMeta
}

func NewFNS() *FNS {
	return &FNS{
		byID:  make(map[ObjectID]*ObjectMeta),
		byKey: make(map[string]ObjectID),
	}
}

func (f *FNS) CreateObject(oid ObjectID, flatKey string, blob BlobID, size int) {
	meta := &ObjectMeta{
		ObjectID: oid,
		BlobID:   blob,
		Size:     size,
		FlatKey:  flatKey,
	}
	f.byID[oid] = meta
	f.byKey[flatKey] = oid
}

// S3 通过扁平 Key 找元数据
func (f *FNS) ResolveByFlatKey(flatKey string) (*ObjectMeta, error) {
	oid, ok := f.byKey[flatKey]
	if !ok {
		return nil, fmt.Errorf("object flatKey not found: %s", flatKey)
	}
	return f.byID[oid], nil
}

// ========== HNS：层级命名空间 ==========
// 管目录树、父子关系、路径查找
type Inode struct {
	ID       InodeID // uint64
	Name     string
	ParentID InodeID
	IsDir    bool
	Children map[string]InodeID // 名字 -> 子 inode
	ObjectID ObjectID           // 文件关联到 FNS 的哪个对象;
}

type HNS struct {
	root   InodeID
	inodes map[InodeID]*Inode
}

func NewHNS() *HNS {
	root := InodeID(1)
	return &HNS{
		inodes: map[InodeID]*Inode{
			root: {
				ID:       root,
				Name:     "/",
				IsDir:    true,
				Children: make(map[string]InodeID),
			},
		},
		root: root,
	}
}

var nextInode InodeID = 2

func (h *HNS) Mkdir(parent InodeID, name string) InodeID {
	id := nextInode
	nextInode++
	h.inodes[id] = &Inode{
		ID:       id,
		Name:     name,
		ParentID: parent,
		IsDir:    true,
		Children: make(map[string]InodeID),
	}
	h.inodes[parent].Children[name] = id
	return id
}

func (h *HNS) CreateFile(parent InodeID, name string, oid ObjectID) InodeID {
	id := nextInode
	nextInode++
	h.inodes[id] = &Inode{
		ID:       id,
		Name:     name,
		ParentID: parent,
		IsDir:    false,
		ObjectID: oid,
	}
	h.inodes[parent].Children[name] = id
	return id
}

// POSIX 按路径查找 inode
func (h *HNS) Lookup(p string) (*Inode, error) {
	p = path.Clean("/" + p)
	if p == "/" {
		return h.inodes[h.root], nil
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	curNode := h.inodes[h.root]
	for _, part := range parts {
		id, ok := curNode.Children[part]
		if !ok {
			return nil, fmt.Errorf("path not found: %s", p)
		}
		curNode = h.inodes[id]
	}
	return curNode, nil
}

// 大规模目录重命名：只改 层级HNS 父子指针，不动 扁平化FNS
func (h *HNS) RenameDir(parent InodeID, oldName, newName string) error {
	dirID, ok := h.inodes[parent].Children[oldName]
	if !ok {
		return fmt.Errorf("dir not found: %s", oldName)
	}
	dirNode := h.inodes[dirID]
	delete(h.inodes[parent].Children, oldName)
	dirNode.Name = newName
	h.inodes[parent].Children[newName] = dirID
	return nil
}

// ========== 统一访问层 ==========
type RedStore struct {
	Blobs *BlobStore
	FNS   *FNS
	HNS   *HNS
}

// S3 风格访问：通过扁平 key 查 FNS
func (r *RedStore) S3Get(flatKey string) ([]byte, error) {
	meta, err := r.FNS.ResolveByFlatKey(flatKey)
	if err != nil {
		return nil, err
	}
	return r.Blobs.Get(meta.BlobID), nil
}

// POSIX/RedFuse 风格访问：先走 HNS 路径解析，再通过 ObjectID 找 FNS 和 Blob
func (r *RedStore) PosixRead(p string) ([]byte, error) {
	inode, err := r.HNS.Lookup(p)
	if err != nil {
		return nil, err
	}
	if inode.IsDir {
		return nil, fmt.Errorf("is a directory")
	}
	meta := r.FNS.byID[inode.ObjectID]
	if meta == nil {
		return nil, fmt.Errorf("object meta missing")
	}
	return r.Blobs.Get(meta.BlobID), nil
}

func main() {
	blobs := &BlobStore{data: make(map[BlobID][]byte)}
	fns := NewFNS()
	hns := NewHNS()

	store := &RedStore{Blobs: blobs, FNS: fns, HNS: hns}

	// 1. 写一份数据(底层只有一份 Blob), 一份数据,同时存在两个ID;
	content := []byte("hello unified storage")
	blobID := BlobID("blob-001")
	objectID := ObjectID("obj-001")
	blobs.Put(blobID, content)

	// FNS 登记对象元数据与位置
	fns.CreateObject(objectID, "data/report.txt", blobID, len(content))

	// HNS 挂目录树：/data/report.txt -> 指向同一个 objectID
	root := hns.root
	dataDir := hns.Mkdir(root, "data")
	hns.CreateFile(dataDir, "report.txt", objectID)

	// 2. S3 方式读
	b1, _ := store.S3Get("data/report.txt")
	fmt.Println("S3读:", string(b1))

	// 3. POSIX 方式读
	b2, _ := store.PosixRead("/data/report.txt")
	fmt.Println("POSIX读:", string(b2))

	// 4. 大规模目录重命名：把 /data 改名成 /archive
	// 只改 HNS 的一个父子映射；FNS 和 Blob 完全不动
	hns.RenameDir(root, "data", "archive")

	b3, _ := store.PosixRead("/archive/report.txt")
	fmt.Println("重命名后POSIX读:", string(b3))

	// 底层还是同一个 Blob / 同一个 ObjectID
	fmt.Println("Blob相同:", blobs.Get(blobID))
}
