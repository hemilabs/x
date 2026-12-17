// Copyright (c) 2013-2016 The btcsuite developers
// Copyright (c) 2015-2020 The Decred developers
// Copyright (c) 2025 Hemi Labs, Inc.
//
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package merkle

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sort"
)

// Errors that VerifyAuthPath returns.
var (
	// ErrEmpty is returned when the branch has no leaves or no hashes.
	ErrEmpty = errors.New("empty merkle branch")

	// ErrNoMatch is returned when the branch reaches the root but
	// marks no leaf as a match.
	ErrNoMatch = errors.New("merkle branch matches no leaf")

	// ErrLeafNotFound is returned when the branch marks leaves as
	// matches, but the given leaf is not one of them.
	ErrLeafNotFound = errors.New("leaf not proven by merkle branch")

	// ErrRootMismatch is returned when the root of the branch is not
	// the given root.
	ErrRootMismatch = errors.New("merkle root mismatch")

	// ErrMalformed is returned when a branch, root or leaf does not
	// have the correct format.  An example is a branch with too few
	// flag bits or hashes for NumLeaves.
	ErrMalformed = errors.New("malformed merkle branch")
)

// Errors that Sorted and Ordered return.
var (
	// ErrNilLeaf is returned when a leaf is nil.
	ErrNilLeaf = errors.New("nil merkle leaf")

	// ErrDuplicate is returned when two leaves are equal.
	ErrDuplicate = errors.New("duplicate merkle leaf")
)

// XXX debate wrapping this in type and make the merkle tree opaque.
// XXX this needs some encoding stuff as well.
type sortableSlice []*[sha256.Size]byte

func (s sortableSlice) Len() int           { return len(s) }
func (s sortableSlice) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }
func (s sortableSlice) Less(i, j int) bool { return bytes.Compare(s[i][:], s[j][:]) < 0 }

// calcTreeWidth returns the number of nodes (width) of a merkle tree with num
// leaves at the given height.
func calcTreeWidth(num, height uint32) uint32 {
	// Use uint64, so a large num does not wrap.
	return uint32((uint64(num) + (1 << height) - 1) >> height)
}

func treeHeight(num uint32) uint32 {
	if num == 0 {
		return 0
	}
	return uint32(bits.Len32(num - 1))
}

// checkLeaves returns an error if a leaf is nil or two leaves are equal.
// Equal leaves let two lists share a root, for example [a b c] and
// [a b c c], and make a proof fail on equal siblings.
func checkLeaves(leaves []*[sha256.Size]byte) error {
	seen := make(map[[sha256.Size]byte]struct{}, len(leaves))
	for i, l := range leaves {
		if l == nil {
			return fmt.Errorf("%w: leaf %d", ErrNilLeaf, i)
		}
		if _, ok := seen[*l]; ok {
			return fmt.Errorf("%w: leaf %d", ErrDuplicate, i)
		}
		seen[*l] = struct{}{}
	}
	return nil
}

// SortLeaves returns a sorted copy of leaves.  This is the leaf order of a
// tree from Sorted, so give it to AuthPath for such a tree.
func SortLeaves(leaves []*[sha256.Size]byte) []*[sha256.Size]byte {
	s := slices.Clone(leaves)
	sort.Sort(sortableSlice(s))
	return s
}

// Leaves and internal nodes hash with different prefixes, as in RFC 6962.
// For this reason, an internal node cannot pass as a leaf.
const (
	leafPrefix = 0x00
	nodePrefix = 0x01
)

// leafHash returns sha256(0x00 || leaf).
func leafHash(leaf *[sha256.Size]byte) *[sha256.Size]byte {
	var b [1 + sha256.Size]byte
	b[0] = leafPrefix
	copy(b[1:], leaf[:])
	rv := sha256.Sum256(b[:])
	return &rv
}

// nodeHash returns sha256(0x01 || left || right).
func nodeHash(left, right *[sha256.Size]byte) *[sha256.Size]byte {
	var b [1 + 2*sha256.Size]byte
	b[0] = nodePrefix
	copy(b[1:], left[:])
	copy(b[1+sha256.Size:], right[:])
	rv := sha256.Sum256(b[:])
	return &rv
}

// nextPowerOfTwo returns the next highest power of two from a given number if
// it is not already a power of two.  This is a helper function used during the
// calculation of a merkle tree.
func nextPowerOfTwo(n int) int {
	// Return the number if it's already a power of 2.
	if n&(n-1) == 0 {
		return n
	}
	return 1 << uint64(bits.Len(uint(n)))
}

// tree creates a merkle tree from a slice of hash pointers.
//
// It stores it using a linear array, and returns a slice of the backing array.
// A linear array was chosen as opposed to an actual tree structure since it
// uses about half as much memory.  The following describes a merkle tree and
// how it is stored in a linear array.
//
// A merkle tree is a tree in which every non-leaf node is the hash of its
// children nodes.  A diagram depicting how this works for decred transactions
// where h(x) is a shas256 hash follows:
//
//	         root = h1234 = h(h12 + h34)
//	        /                           \
//	  h12 = h(h1 + h2)            h34 = h(h3 + h4)
//	   /            \              /            \
//	h1 = h(tx1)  h2 = h(tx2)    h3 = h(tx3)  h4 = h(tx4)
//
// The above stored as a linear array is as follows:
//
//	[h1 h2 h3 h4 h12 h34 root]
//
// As the above shows, the merkle root is always the last element in the array.
// Leaves hash as sha256(0x00 || leaf) and nodes as sha256(0x01 || left ||
// right), so the array holds leaf hashes, not the leaves.
//
// The number of inputs is not always a power of two which results in a
// balanced tree structure as above.  In that case, parent nodes with no
// children are also zero and parent nodes with only a single left node
// are calculated by concatenating the left node with itself before hashing.
// Since this function uses nodes that are pointers to the hashes, empty nodes
// will be nil.
//
// If the sorted flag is true we sort a copy of the hashes in order to always
// generate the same merkle tree regardless of input order.
//
// A nil or duplicate leaf is an error.
func tree(hashes []*[sha256.Size]byte, sorted bool) ([]*[sha256.Size]byte, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	if err := checkLeaves(hashes); err != nil {
		return nil, err
	}

	if sorted {
		hashes = SortLeaves(hashes)
	}

	// Calculate how many entries are required to hold the binary merkle
	// tree as a linear array and create an array of that size.
	nextPoT := nextPowerOfTwo(len(hashes))
	arraySize := nextPoT*2 - 1

	merkles := make([]*[sha256.Size]byte, arraySize)
	for i, h := range hashes {
		merkles[i] = leafHash(h)
	}

	// Start the array offset after the last transaction and adjusted to the
	// next power of two.
	offset := nextPoT
	for i := 0; i < arraySize-1; i += 2 {
		switch {
		// When there is no left child node, the parent is nil too.
		case merkles[i] == nil:
			merkles[offset] = nil

		// When there is no right child, the parent is generated by
		// hashing the concatenation of the left child with itself.
		case merkles[i+1] == nil:
			newHash := nodeHash(merkles[i], merkles[i])
			merkles[offset] = newHash

		// The normal case sets the parent node to the hash of the
		// concatenation of the left and right children.
		default:
			newHash := nodeHash(merkles[i], merkles[i+1])
			merkles[offset] = newHash
		}
		offset++
	}

	return merkles, nil
}

// Sorted returns a merkle tree from the hashes. The hashes will be sorted
// prior to generating the tree.  Regardless of insertion order, given the same
// hashes the merkle root will always be the same.  It returns the tree and the
// last element is the merkle root.  It does not change the order of hashes.
// A nil or duplicate leaf is an error.
func Sorted(hashes []*[sha256.Size]byte) ([]*[sha256.Size]byte, error) {
	return tree(hashes, true)
}

// Ordered returns a merkle tree from the hashes that maintains insertion
// order. This function must be called to deal with with odd number of hashes
// and other corner cases per the spec. it returns the tree and the last
// element is the merkle root.  A nil or duplicate leaf is an error.
func Ordered(hashes []*[sha256.Size]byte) ([]*[sha256.Size]byte, error) {
	return tree(hashes, false)
}

// TreeRoot returns the merkle root of a tree that Sorted or Ordered built.
// It returns nil for an empty tree.  The argument is a tree, not a list of
// leaves.
func TreeRoot(tree []*[sha256.Size]byte) *[sha256.Size]byte {
	if len(tree) == 0 {
		return nil
	}
	return tree[len(tree)-1]
}

// authPath is used to house intermediate information needed to generate a
// Branch.
type authPath struct {
	numLeaves   uint32
	matchedBits []byte
	bits        []byte
	allHashes   []*[sha256.Size]byte
	finalHashes []*[sha256.Size]byte
}

// calcHash returns the hash for a sub-tree given a depth-first height and
// node position.
func (a *authPath) calcHash(height, pos uint32) *[sha256.Size]byte {
	if height == 0 {
		return leafHash(a.allHashes[pos])
	}

	var right *[sha256.Size]byte
	left := a.calcHash(height-1, pos*2)
	if pos*2+1 < calcTreeWidth(a.numLeaves, height-1) {
		right = a.calcHash(height-1, pos*2+1)
	} else {
		right = left
	}
	return nodeHash(left, right)
}

// traverseAndBuild builds a partial merkle tree using a recursive depth-first
// approach.
func (a *authPath) traverseAndBuild(height, pos uint32) {
	// Determine whether this node is a parent of a matched node.
	// Use uint64, so the leaf range of a large tree does not wrap.
	var isParent byte
	first := uint64(pos) << height
	last := min(uint64(pos+1)<<height, uint64(a.numLeaves))
	for i := first; i < last; i++ {
		isParent |= a.matchedBits[i]
	}
	a.bits = append(a.bits, isParent)

	// A leaf goes in as the leaf itself; the verifier hashes it.
	if height == 0 {
		a.finalHashes = append(a.finalHashes, a.allHashes[pos])
		return
	}

	// A subtree without a matched leaf goes in as its node hash.
	if isParent == 0x00 {
		a.finalHashes = append(a.finalHashes, a.calcHash(height, pos))
		return
	}

	// Descend into the left child and process its sub-tree.
	a.traverseAndBuild(height-1, pos*2)

	// Descend into the right child and process its sub-tree if
	// there is one.
	if pos*2+1 < calcTreeWidth(a.numLeaves, height-1) {
		a.traverseAndBuild(height-1, pos*2+1)
	}
}

// Branch is a cooked merkle authentication path that can be transmitted
// over a wire and can be verified on the other end.
//
// Hashes holds, in depth-first order, the leaf itself for each leaf in the
// branch, and the node hash for each subtree without a matched leaf.
//
// One proof can have more than one valid encoding.  For example, a subtree
// without the matched leaf can go in as one hash or as the hashes of its
// two children.  Do not identify or compare proofs by their bytes.
type Branch struct {
	NumLeaves uint32              // Nuber of leaves
	Hashes    [][sha256.Size]byte // Leaves and node hashes
	Flags     []byte              // Bitmap of merkle tree
}

// AuthPath returns a Merkle tree authentication path for hash.  The leaves
// must be in tree order: for a tree from Sorted, use SortLeaves.  It returns
// nil if hash is not a leaf, if a leaf is nil, if hash is in leaves more
// than one time, or if there are more leaves than NumLeaves can hold.
//
// AuthPath does not look for other duplicate leaves.  Sorted and Ordered
// reject them, so no root exists that a branch from such leaves can prove.
func AuthPath(leaves []*[sha256.Size]byte, hash *[sha256.Size]byte) *Branch {
	if len(leaves) == 0 || uint64(len(leaves)) > math.MaxUint32 {
		return nil
	}
	if hash == nil {
		return nil
	}
	numLeaves := uint32(len(leaves))
	ap := authPath{
		numLeaves:   numLeaves,
		matchedBits: make([]byte, 0, numLeaves),
		allHashes:   leaves,
	}

	var found bool
	for _, v := range ap.allHashes {
		if v == nil {
			return nil
		}
		if *v == *hash {
			if found {
				return nil
			}
			ap.matchedBits = append(ap.matchedBits, 0x01)
			found = true
		} else {
			ap.matchedBits = append(ap.matchedBits, 0x00)
		}
	}
	if !found {
		return nil
	}

	// Build the depth-first partial merkle tree.
	ap.traverseAndBuild(treeHeight(numLeaves), 0)

	// Create merkle branch.
	mb := &Branch{
		NumLeaves: numLeaves,
		Hashes:    make([][sha256.Size]byte, 0, len(ap.finalHashes)),
		Flags:     make([]byte, (len(ap.bits)+7)/8),
	}

	// Create bitmap.
	for i := uint32(0); i < uint32(len(ap.bits)); i++ {
		mb.Flags[i/8] |= ap.bits[i] << (i % 8)
	}

	// Copy hashes
	for _, hash := range ap.finalHashes {
		mb.Hashes = append(mb.Hashes, *hash)
	}

	return mb
}

// merkleBranch holds intermediate state while validating a merkle path.
type merkleBranch struct {
	numLeaves uint32
	bitsUsed  uint32
	hashUsed  uint32
	hashes    [][sha256.Size]byte
	inHashes  [][sha256.Size]byte
	flags     []byte // bitmap, read LSB first in each byte
}

// extract recurses over the merkleBranch and returns the merkle root.
func (m *merkleBranch) extract(height, pos uint32) (*[sha256.Size]byte, error) {
	// The branch comes from the prover, so it can be short.
	if uint64(m.bitsUsed) >= uint64(len(m.flags))*8 {
		return nil, fmt.Errorf("%w: out of flag bits", ErrMalformed)
	}
	parentOfMatch := (m.flags[m.bitsUsed/8] >> (m.bitsUsed % 8)) & 0x01
	m.bitsUsed++
	if height == 0 || parentOfMatch == 0 {
		if int(m.hashUsed) >= len(m.inHashes) {
			return nil, fmt.Errorf("%w: out of hashes", ErrMalformed)
		}
		hash := m.inHashes[m.hashUsed]
		m.hashUsed++
		if height > 0 {
			return &hash, nil
		}
		if parentOfMatch == 1 {
			m.hashes = append(m.hashes, hash)
		}
		return leafHash(&hash), nil
	}

	left, err := m.extract(height-1, pos*2)
	if err != nil {
		return nil, err
	}
	if pos*2+1 < calcTreeWidth(m.numLeaves, height-1) {
		right, err := m.extract(height-1, pos*2+1)
		if err != nil {
			return nil, err
		}
		if *left == *right {
			return nil, fmt.Errorf("%w: equivalent hashes", ErrMalformed)
		}

		return nodeHash(left, right), nil
	}

	return nodeHash(left, left), nil
}

// VerifyAuthPath verifies that the Branch proves leaf under root.  The root
// and NumLeaves must come from a trusted source.  It proves membership only,
// not the position of the leaf.  It returns nil when the proof is valid.  It
// returns ErrRootMismatch, ErrNoMatch or ErrLeafNotFound when the branch
// does not prove leaf under root, and another error for a malformed branch.
func VerifyAuthPath(mb *Branch, root, leaf *[sha256.Size]byte) error {
	if mb == nil || mb.NumLeaves == 0 || len(mb.Hashes) == 0 {
		return ErrEmpty
	}
	if root == nil || leaf == nil {
		return fmt.Errorf("%w: nil root or leaf", ErrMalformed)
	}

	// The hashes cover subtrees that each hold a leaf, so there are at
	// most NumLeaves of them.
	if uint64(len(mb.Hashes)) > uint64(mb.NumLeaves) {
		return fmt.Errorf("%w: more hashes than leaves", ErrMalformed)
	}

	m := &merkleBranch{
		flags:     mb.Flags,
		inHashes:  mb.Hashes,
		numLeaves: mb.NumLeaves,
	}

	height := treeHeight(mb.NumLeaves)
	merkleRoot, err := m.extract(height, 0)
	if err != nil {
		return err
	}

	// Validate that we consumed all flag bytes, and that the unused high
	// bits of the last byte are zero.
	if uint64(len(mb.Flags)) != (uint64(m.bitsUsed)+7)/8 {
		return fmt.Errorf("%w: did not consume all flag bytes", ErrMalformed)
	}
	if rem := m.bitsUsed % 8; rem != 0 && mb.Flags[len(mb.Flags)-1]>>rem != 0 {
		return fmt.Errorf("%w: non-zero flag padding", ErrMalformed)
	}

	if m.hashUsed != uint32(len(mb.Hashes)) {
		return fmt.Errorf("%w: did not consume all hashes", ErrMalformed)
	}

	if *merkleRoot != *root {
		return ErrRootMismatch
	}

	// The branch must prove the leaf, not only reach the root.
	if len(m.hashes) == 0 {
		return ErrNoMatch
	}
	if !slices.Contains(m.hashes, *leaf) {
		return ErrLeafNotFound
	}

	return nil
}
