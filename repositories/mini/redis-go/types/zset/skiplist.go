package zset

import (
	"cmp"
	"math/rand/v2"
)

const maxLevel = 32

type skipList struct {
	header, tail *node
	length       int
	level        int
}

type node struct {
	member   string
	score    float64
	backward *node
	levels   []level
}

type level struct {
	forward *node
	span    int
}

func newSkipList() *skipList {
	// 哨兵预留所有层，空表只启用第 0 层。
	return &skipList{
		header: &node{levels: make([]level, maxLevel)},
		level:  1,
	}
}

// compareWithNode 先比较分数，同分时按成员字节序比较。nil 表示表尾，排在所有节点之后。
func compareWithNode(score float64, member string, n *node) int {
	if n == nil {
		return -1
	}
	if order := cmp.Compare(score, n.score); order != 0 {
		return order
	}
	return cmp.Compare(member, n.member)
}

func randomLevel() int {
	return levelFromBits(rand.Uint64())
}

// 每两位随机数决定一次晋升，只有 00 才晋升，概率为 1/4。
// 从第 1 层升到第 32 层最多用掉 62 位。
func levelFromBits(bits uint64) int {
	height := 1
	for height < maxLevel && bits&3 == 0 {
		height++
		bits >>= 2
	}
	return height
}

// findInsertPosition 返回各有效层中严格排在目标之前的最后一个节点，
// 以及从哨兵到该节点的累计跨度。没有前驱成员时，返回哨兵和 0。
func (sl *skipList) findInsertPosition(score float64, member string) (update [maxLevel]*node, rank [maxLevel]int) {
	current := sl.header
	traversed := 0
	for i := sl.level - 1; i >= 0; i-- {
		for compareWithNode(score, member, current.levels[i].forward) > 0 {
			traversed += current.levels[i].span
			current = current.levels[i].forward
		}
		update[i] = current
		rank[i] = traversed
	}
	return update, rank
}

// insert 按指定层高创建并插入节点，调用方保证成员唯一且层高在 [1, maxLevel] 内。
func (sl *skipList) insert(score float64, member string, height int) *node {
	n := &node{score: score, member: member, levels: make([]level, height)}
	sl.insertNode(n)
	return n
}

// insertNode 将节点接入跳表，改分后也可以重新插入已摘下的节点。
func (sl *skipList) insertNode(n *node) {
	update, rank := sl.findInsertPosition(n.score, n.member)
	height := len(n.levels)

	// 新增层只有哨兵，插入前到表尾的跨度等于原表长度。
	for i := sl.level; i < height; i++ {
		update[i] = sl.header
		sl.header.levels[i] = level{span: sl.length}
	}
	sl.level = max(sl.level, height)

	// 按底层距离拆分前驱的跨度，前半段包含新节点。
	for i := range n.levels {
		prev := &update[i].levels[i]
		distance := rank[0] - rank[i]
		n.levels[i] = level{forward: prev.forward, span: prev.span - distance}
		*prev = level{forward: n, span: distance + 1}
	}
	// 更高层的指针跨过新节点，目标不变，跨度加一。
	for i := height; i < sl.level; i++ {
		update[i].levels[i].span++
	}

	n.backward = update[0]
	if n.backward == sl.header {
		n.backward = nil
	}
	if next := n.levels[0].forward; next != nil {
		next.backward = n
	} else {
		sl.tail = n
	}
	sl.length++
}

// unlinkNode 摘除指定节点，保留成员、分数和层高以便重插。
func (sl *skipList) unlinkNode(n *node) bool {
	if n == nil {
		return false
	}
	update, _ := sl.findInsertPosition(n.score, n.member)
	if update[0].levels[0].forward != n {
		return false
	}

	for i := 0; i < sl.level; i++ {
		prev := &update[i].levels[i]
		if prev.forward == n {
			// 合并两段跨度，扣除被摘下的节点。
			prev.span += n.levels[i].span - 1
			prev.forward = n.levels[i].forward
		} else {
			// 这一层直接跨过目标节点，只需缩短跨度。
			prev.span--
		}
	}

	if next := n.levels[0].forward; next != nil {
		next.backward = n.backward
	} else {
		sl.tail = n.backward
	}
	for sl.level > 1 && sl.header.levels[sl.level-1].forward == nil {
		sl.level--
		sl.header.levels[sl.level].span = 0
	}
	sl.length--

	n.backward = nil
	clear(n.levels)
	return true
}
