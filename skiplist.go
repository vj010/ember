package ember

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
)

const nodeOverhead = 48

type Node struct {
	key                  []byte
	val                  []byte
	level                int
	nextCurrentLevelNode *Node
	lowerLevelNode       *Node
	isHead               bool
	kind                 Kind
}

func (n *Node) Print() {
	fmt.Printf("(key:%v, val:%v, level:%v, nextCurrentLevelNode:%v, lowerLevelNode:%v, is Head:%v, kind:%v)", n.key, n.val, n.level, n.nextCurrentLevelNode, n.lowerLevelNode, n.isHead, n.kind)
}

type SkipList struct { /* head node, current height, count, approx size, random source */
	lanes           []*Node
	count           int
	approximateSize int
}

func NewSkipList() *SkipList {
	lanes := make([]*Node, 0)
	lanes = append(lanes, &Node{level: 0, isHead: true, nextCurrentLevelNode: nil, lowerLevelNode: nil, kind: KindPut})
	return &SkipList{
		lanes:           lanes,
		count:           0,
		approximateSize: 0,
	}
}

func goToHigherLane() bool {
	return rand.IntN(2) == 1
}

// Put inserts key/value, or overwrites the value if key exists. Copies both.
func (s *SkipList) Put(key, value []byte) {
	s.insertOrOverwriteNode(key, value, KindPut)
}

func (s *SkipList) insertOrOverwriteNode(key, value []byte, kind Kind) {
	var startingNode *Node
	var lowerLevelNewNode *Node
	currentLaneCount := len(s.lanes)
	var parentNodes []*Node = make([]*Node, 0, currentLaneCount)
	var oldValueLen int
	var keyExists bool
	for i := currentLaneCount - 1; i >= 0; i-- {
		if startingNode != nil {
			startingNode = startingNode.lowerLevelNode
		} else {
			startingNode = s.lanes[i]
		}
		// Find the position to insert the new node
		foundNode, keyMatched := s.findParentOrExactNode(startingNode, key)
		keyExists = keyMatched
		startingNode = foundNode
		if keyMatched {
			oldValueLen = len(foundNode.val)
			foundNode.val = clone(value)
			foundNode.kind = kind
		}
		parentNodes = append(parentNodes, foundNode)
	}

	if keyExists {
		s.approximateSize -= oldValueLen
		s.approximateSize += len(value)
		return
	}

	slices.Reverse(parentNodes)

	var newNodeAdded bool

	for i := 0; i <= len(parentNodes); i++ {
		if i >= len(parentNodes) {
			s.lanes = append(s.lanes, &Node{isHead: true, level: i, lowerLevelNode: nil, nextCurrentLevelNode: nil, kind: kind})
			s.lanes[i].lowerLevelNode = s.lanes[i-1]
			s.lanes[i].nextCurrentLevelNode = &Node{level: i, key: clone(key), val: clone(value), nextCurrentLevelNode: nil, lowerLevelNode: lowerLevelNewNode, kind: kind}
			break
		}
		tmp := parentNodes[i].nextCurrentLevelNode
		newNode := &Node{level: i, key: clone(key), val: clone(value), nextCurrentLevelNode: tmp, lowerLevelNode: lowerLevelNewNode, kind: kind}
		parentNodes[i].nextCurrentLevelNode = newNode
		newNodeAdded = true
		if !goToHigherLane() {
			break
		}
		lowerLevelNewNode = newNode
	}
	if newNodeAdded {
		s.count++
		s.approximateSize += len(key) + len(value) + nodeOverhead
	}
}

// Get returns a copy of the value and true, or nil and false if absent.
// A present key with an empty value returns a non-nil empty slice.
func (s *SkipList) Get(key []byte) ([]byte, bool) {
	var prevLaneNode *Node
	for i := len(s.lanes) - 1; i >= 0; i-- {
		var startingNode *Node
		if prevLaneNode != nil {
			startingNode = prevLaneNode.lowerLevelNode
		} else {
			startingNode = s.lanes[i]
		}
		foundNode, keyMatched := s.findParentOrExactNode(startingNode, key)
		if keyMatched {
			if foundNode.kind == KindDelete {
				return nil, false
			}
			return clone(foundNode.val), true
		}
		prevLaneNode = foundNode

	}
	return nil, false
}

// Len is the number of distinct keys.
func (s *SkipList) Len() int {
	return s.count
}

// ApproxSize is an estimate of memory used by keys, values and node overhead.
func (s *SkipList) ApproxSize() int {
	return s.approximateSize
}

func (s *SkipList) findParentOrExactNode(startingNode *Node, key []byte) (*Node, bool) {
	currentNode := startingNode
	var prevNode *Node
	for (currentNode != nil) && (bytes.Compare(currentNode.key, key) < 0 || currentNode.isHead) {
		prevNode = currentNode
		currentNode = currentNode.nextCurrentLevelNode
	}
	if currentNode != nil && bytes.Equal(currentNode.key, key) {
		return currentNode, true
	}
	return prevNode, false
}

func (s *SkipList) Print() {
	for i, head := range s.lanes {
		currentNode := head
		fmt.Printf("lane:%v ", i)
		for currentNode != nil {
			fmt.Printf(" (key:%v, value:%v, level:%v, lowerLevelNode:%v) ", currentNode.key, currentNode.val, currentNode.level, currentNode.lowerLevelNode)
			currentNode = currentNode.nextCurrentLevelNode
		}
		fmt.Print("\n")
	}
}

// Delete records a tombstone for key (even if key was never written).
func (s *SkipList) Delete(key []byte) {
	s.insertOrOverwriteNode(key, nil, KindDelete)
}

// Lookup distinguishes absent / live / deleted. For a tombstone it returns
// (nil or empty, KindDelete, true). For an absent key: (nil, 0, false).
// The returned value is a copy.
func (s *SkipList) Lookup(key []byte) (value []byte, kind Kind, found bool) {
	var prevLaneNode *Node
	for i := len(s.lanes) - 1; i >= 0; i-- {
		var startingNode *Node
		if prevLaneNode != nil {
			startingNode = prevLaneNode.lowerLevelNode
		} else {
			startingNode = s.lanes[i]
		}
		foundNode, keyMatched := s.findParentOrExactNode(startingNode, key)
		if keyMatched {
			if foundNode.kind == KindDelete {
				return nil, KindDelete, true
			}
			return clone(foundNode.val), KindPut, true
		}
		prevLaneNode = foundNode

	}
	return nil, 0, false
}

// Apply performs the change a log record describes (used when rebuilding from the WAL).
func (s *SkipList) Apply(r Record) {
	switch r.Kind {
	case KindPut:
		s.insertOrOverwriteNode(r.Key, r.Value, KindPut)
	case KindDelete:
		s.insertOrOverwriteNode(r.Key, nil, KindDelete)
	}
}

type Iterator struct {
	currentNode *Node
	skipList    *SkipList
}

func (s *SkipList) NewIterator() *Iterator {
	return &Iterator{skipList: s, currentNode: nil}
}

func (it *Iterator) SeekToFirst() {
	it.currentNode = it.skipList.lanes[0].nextCurrentLevelNode
}

func (it *Iterator) Seek(key []byte) {
	laneCount := len(it.skipList.lanes)
	var foundNode *Node
	var keyMatched bool
	var startingNode *Node
	for i := laneCount - 1; i >= 0; i-- {
		if startingNode == nil {
			startingNode = it.skipList.lanes[i]
		}
		foundNode, keyMatched = it.skipList.findParentOrExactNode(startingNode, key)
		startingNode = foundNode.lowerLevelNode
	}
	if keyMatched {
		it.currentNode = foundNode
	} else {
		for foundNode != nil && (bytes.Compare(foundNode.key, key) < 0 || foundNode.isHead) {
			foundNode = foundNode.nextCurrentLevelNode
		}
		if foundNode == nil {
			it.currentNode = nil
		} else {
			it.currentNode = foundNode
		}
	}

} // first entry with key >= target

func (it *Iterator) Valid() bool {
	return it.currentNode != nil
}

func (it *Iterator) Next() {
	if it.currentNode != nil {
		it.currentNode = it.currentNode.nextCurrentLevelNode
	}
}

// The returned slice is owned by the skiplist; do not modify it
func (it *Iterator) Key() []byte {
	if it.currentNode != nil {
		return it.currentNode.key
	}
	return nil
}

// The returned slice is owned by the skiplist; do not modify it
func (it *Iterator) Value() []byte {
	if it.currentNode != nil {
		return it.currentNode.val
	}
	return nil
}

func (it *Iterator) Kind() Kind {
	if it.currentNode != nil {
		return it.currentNode.kind
	}
	return 0
}
