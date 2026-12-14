package zset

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
