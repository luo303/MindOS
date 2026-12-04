package agent

// Hit 是知识检索适配器返回的一条分块。
type Hit struct {
	DocumentID  int64
	ChunkID     int64
	Seq         int
	Title       string
	Heading     string
	Content     string
	StartOffset int
	EndOffset   int
	Similarity  float64
	// RRFScore 只用于"本次依据"面板展示融合分数；模型看不到它。
	RRFScore float64
}

// Numbered 是"带编号的片段"，编号就是模型要引用的 [n]。
type Numbered struct {
	N int
	Hit
}

// Registry 保存本次问答登记过的片段，并负责分配编号。
// 工具、回调和快照恢复在运行所在的 goroutine 顺序执行，不共享登记表。
type Registry struct {
	order   []Numbered
	byChunk map[int64]int
	last    int
}

// NewRegistry 创建一个空登记表。一次问答一个，不复用。
func NewRegistry() *Registry {
	return &Registry{byChunk: make(map[int64]int)}
}

// Register 给一批片段分配编号，返回带编号的视图。
// 同一个分块再次出现时复用原编号。
func (r *Registry) Register(hits []Hit) []Numbered {
	out := make([]Numbered, 0, len(hits))
	for _, hit := range hits {
		if n, ok := r.byChunk[hit.ChunkID]; ok {
			out = append(out, Numbered{N: n, Hit: hit})
			continue
		}
		r.last++
		n := r.last
		entry := Numbered{N: n, Hit: hit}
		r.order = append(r.order, entry)
		r.byChunk[hit.ChunkID] = n
		out = append(out, entry)
	}
	return out
}

// Get 按编号取片段。第二个返回值是"这个编号是否存在"。
func (r *Registry) Get(n int) (Numbered, bool) {
	for _, entry := range r.order {
		if entry.N == n {
			return entry, true
		}
	}
	return Numbered{}, false
}

// All 返回登记过的全部片段（副本），用于落 qa_runs 与前端"本次依据"。
func (r *Registry) All() []Numbered {
	out := make([]Numbered, len(r.order))
	copy(out, r.order)
	return out
}

func (r *Registry) restore(entries []Numbered, last int) {
	r.last = last
	for _, entry := range entries {
		r.order = append(r.order, entry)
		r.byChunk[entry.ChunkID] = entry.N
	}
}
