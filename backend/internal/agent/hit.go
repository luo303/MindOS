package agent

// Hit 是一条检索命中的分块。
//
// 与 knowledge.Hit 字段相同但不共用类型：agent 包是通用能力，
// 不该被某个模块的模型绑住。转换发生在装配层（cmd/server），
// 那段代码只有一行循环，换来的是这个包可以脱离数据库测试。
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
//
// 为什么编号必须由宿主分配而不是让模型自己数：模型看到的编号是我们给的，
// 它只能引用已存在的号；输出里出现没登记过的号，一律判 ungrounded。
// 这样"编造引用"在结构上过不了校验，而不是靠 prompt 求它别编。
//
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
//
// 同一个分块再次出现时复用原编号：模型第二次检索命中同一段内容，
// 给它一个新号只会让答案里出现 [3] 和 [7] 指向同一处，用户点进去发现一样。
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

// Len 返回已登记的片段数。
func (r *Registry) Len() int {
	return len(r.order)
}

func (r *Registry) restore(entries []Numbered, last int) {
	r.last = last
	for _, entry := range entries {
		r.order = append(r.order, entry)
		r.byChunk[entry.ChunkID] = entry.N
	}
}
