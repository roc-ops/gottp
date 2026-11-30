package cerberus

// pySort is CPython 3.12's list.sort() (Objects/listobject.c: timsort with
// the powersort merge strategy, binary insertion, galloping) with lt as
// the "<" of the items. It is ported step for step, comparisons and all,
// so that it orders the items as CPython does even when lt is not a
// consistent order: Cerberus's error comparison calls two equal paths
// each less than the other, so the order of such errors depends on which
// comparisons the algorithm makes.
func pySort[T any](a []T, lt func(x, y T) bool) {
	n := len(a)
	if n < 2 {
		return
	}
	ms := &mergeState[T]{a: a, lt: lt, minGallop: minGallop, listlen: n}
	minrun := computeMinrun(n)
	lo := 0
	remaining := n
	for remaining > 0 {
		run, descending := ms.countRun(lo, lo+remaining)
		if descending {
			reverse(a[lo : lo+run])
		}
		if run < minrun {
			force := minrun
			if remaining <= minrun {
				force = remaining
			}
			ms.binarySort(lo, lo+force, lo+run)
			run = force
		}
		ms.foundNewRun(run)
		ms.pending = append(ms.pending, sortRun{base: lo, len: run})
		lo += run
		remaining -= run
	}
	ms.forceCollapse()
}

const minGallop = 7

type sortRun struct {
	base, len int
	power     int
}

type mergeState[T any] struct {
	a         []T
	lt        func(x, y T) bool
	minGallop int
	listlen   int
	pending   []sortRun
	tmp       []T
}

func computeMinrun(n int) int {
	r := 0
	for n >= 64 {
		r |= n & 1
		n >>= 1
	}
	return n + r
}

func reverse[T any](s []T) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

// countRun is count_run: the length of the run at a[lo:hi], and whether
// it is strictly descending.
func (ms *mergeState[T]) countRun(lo, hi int) (int, bool) {
	a := ms.a
	k := lo + 1
	if k == hi {
		return 1, false
	}
	n := 2
	if ms.lt(a[k], a[k-1]) {
		for k = k + 1; k < hi; k, n = k+1, n+1 {
			if !ms.lt(a[k], a[k-1]) {
				break
			}
		}
		return n, true
	}
	for k = k + 1; k < hi; k, n = k+1, n+1 {
		if ms.lt(a[k], a[k-1]) {
			break
		}
	}
	return n, false
}

// binarySort is binarysort: a[lo:start] is sorted; insert a[start:hi].
func (ms *mergeState[T]) binarySort(lo, hi, start int) {
	a := ms.a
	if lo == start {
		start++
	}
	for ; start < hi; start++ {
		l, r := lo, start
		pivot := a[r]
		for l < r {
			p := l + (r-l)>>1
			if ms.lt(pivot, a[p]) {
				r = p
			} else {
				l = p + 1
			}
		}
		copy(a[l+1:start+1], a[l:start])
		a[l] = pivot
	}
}

// powerloop is powerloop: the power of the run at s1 of length n1, before
// a run of length n2, in a list of length n.
func powerloop(s1, n1, n2, n int) int {
	result := 0
	a := 2*s1 + n1
	b := a + n1 + n2
	for {
		result++
		if a >= n {
			a -= n
			b -= n
		} else if b >= n {
			break
		}
		a <<= 1
		b <<= 1
	}
	return result
}

// foundNewRun is found_new_run: merge the pending runs of greater power
// than the topmost's.
func (ms *mergeState[T]) foundNewRun(n2 int) {
	if len(ms.pending) == 0 {
		return
	}
	top := len(ms.pending) - 1
	s1, n1 := ms.pending[top].base, ms.pending[top].len
	power := powerloop(s1, n1, n2, ms.listlen)
	for len(ms.pending) > 1 && ms.pending[len(ms.pending)-2].power > power {
		ms.mergeAt(len(ms.pending) - 2)
	}
	ms.pending[len(ms.pending)-1].power = power
}

// forceCollapse is merge_force_collapse.
func (ms *mergeState[T]) forceCollapse() {
	for len(ms.pending) > 1 {
		n := len(ms.pending) - 2
		if n > 0 && ms.pending[n-1].len < ms.pending[n+1].len {
			n--
		}
		ms.mergeAt(n)
	}
}

// mergeAt is merge_at: merge runs i and i+1.
func (ms *mergeState[T]) mergeAt(i int) {
	p := ms.pending
	baseA, na := p[i].base, p[i].len
	baseB, nb := p[i+1].base, p[i+1].len
	p[i].len = na + nb
	if i == len(p)-3 {
		p[i+1] = p[i+2]
	}
	ms.pending = p[:len(p)-1]

	k := ms.gallopRight(ms.a[baseB], ms.a[baseA:baseA+na], 0)
	baseA += k
	na -= k
	if na == 0 {
		return
	}
	nb = ms.gallopLeft(ms.a[baseA+na-1], ms.a[baseB:baseB+nb], nb-1)
	if nb <= 0 {
		return
	}
	if na <= nb {
		ms.mergeLo(baseA, na, baseB, nb)
	} else {
		ms.mergeHi(baseA, na, baseB, nb)
	}
}

// gallopLeft is gallop_left: where key belongs in a (the leftmost place
// among equal items), searching from hint.
func (ms *mergeState[T]) gallopLeft(key T, a []T, hint int) int {
	n := len(a)
	lastofs, ofs := 0, 1
	if ms.lt(a[hint], key) {
		maxofs := n - hint
		for ofs < maxofs {
			if ms.lt(a[hint+ofs], key) {
				lastofs = ofs
				ofs = ofs<<1 + 1
			} else {
				break
			}
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		lastofs += hint
		ofs += hint
	} else {
		maxofs := hint + 1
		for ofs < maxofs {
			if ms.lt(a[hint-ofs], key) {
				break
			}
			lastofs = ofs
			ofs = ofs<<1 + 1
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		k := lastofs
		lastofs = hint - ofs
		ofs = hint - k
	}
	lastofs++
	for lastofs < ofs {
		m := lastofs + (ofs-lastofs)>>1
		if ms.lt(a[m], key) {
			lastofs = m + 1
		} else {
			ofs = m
		}
	}
	return ofs
}

// gallopRight is gallop_right: where key belongs in a (the rightmost
// place among equal items), searching from hint.
func (ms *mergeState[T]) gallopRight(key T, a []T, hint int) int {
	n := len(a)
	lastofs, ofs := 0, 1
	if ms.lt(key, a[hint]) {
		maxofs := hint + 1
		for ofs < maxofs {
			if ms.lt(key, a[hint-ofs]) {
				lastofs = ofs
				ofs = ofs<<1 + 1
			} else {
				break
			}
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		k := lastofs
		lastofs = hint - ofs
		ofs = hint - k
	} else {
		maxofs := n - hint
		for ofs < maxofs {
			if ms.lt(key, a[hint+ofs]) {
				break
			}
			lastofs = ofs
			ofs = ofs<<1 + 1
		}
		if ofs > maxofs {
			ofs = maxofs
		}
		lastofs += hint
		ofs += hint
	}
	lastofs++
	for lastofs < ofs {
		m := lastofs + (ofs-lastofs)>>1
		if ms.lt(key, a[m]) {
			ofs = m
		} else {
			lastofs = m + 1
		}
	}
	return ofs
}

// mergeLo is merge_lo: merge the na items at baseA with the nb items at
// baseB (= baseA+na), na <= nb, through a copy of the first run.
func (ms *mergeState[T]) mergeLo(baseA, na, baseB, nb int) {
	a := ms.a
	ms.tmp = append(ms.tmp[:0], a[baseA:baseA+na]...)
	tmp := ms.tmp
	dest, pa, pb := baseA, 0, baseB
	a[dest] = a[pb]
	dest++
	pb++
	nb--
	if nb == 0 {
		goto succeed
	}
	if na == 1 {
		goto copyB
	}
	for mg := ms.minGallop; ; {
		acount, bcount := 0, 0
		for {
			if ms.lt(a[pb], tmp[pa]) {
				a[dest] = a[pb]
				dest++
				pb++
				bcount++
				acount = 0
				nb--
				if nb == 0 {
					goto succeed
				}
				if bcount >= mg {
					break
				}
			} else {
				a[dest] = tmp[pa]
				dest++
				pa++
				acount++
				bcount = 0
				na--
				if na == 1 {
					goto copyB
				}
				if acount >= mg {
					break
				}
			}
		}
		mg++
		for {
			if mg > 1 {
				mg--
			}
			ms.minGallop = mg
			k := ms.gallopRight(a[pb], tmp[pa:pa+na], 0)
			acount = k
			if k > 0 {
				copy(a[dest:dest+k], tmp[pa:pa+k])
				dest += k
				pa += k
				na -= k
				if na == 1 {
					goto copyB
				}
				if na == 0 {
					goto succeed
				}
			}
			a[dest] = a[pb]
			dest++
			pb++
			nb--
			if nb == 0 {
				goto succeed
			}
			k = ms.gallopLeft(tmp[pa], a[pb:pb+nb], 0)
			bcount = k
			if k > 0 {
				copy(a[dest:dest+k], a[pb:pb+k])
				dest += k
				pb += k
				nb -= k
				if nb == 0 {
					goto succeed
				}
			}
			a[dest] = tmp[pa]
			dest++
			pa++
			na--
			if na == 1 {
				goto copyB
			}
			if acount < minGallop && bcount < minGallop {
				break
			}
		}
		mg++
		ms.minGallop = mg
	}
succeed:
	if na > 0 {
		copy(a[dest:dest+na], tmp[pa:pa+na])
	}
	return
copyB:
	copy(a[dest:dest+nb], a[pb:pb+nb])
	a[dest+nb] = tmp[pa]
}

// mergeHi is merge_hi: merge the na items at baseA with the nb items at
// baseB (= baseA+na), na > nb, from the right, through a copy of the
// second run.
func (ms *mergeState[T]) mergeHi(baseA, na, baseB, nb int) {
	a := ms.a
	ms.tmp = append(ms.tmp[:0], a[baseB:baseB+nb]...)
	tmp := ms.tmp
	dest := baseB + nb - 1
	pb := nb - 1 // in tmp
	pa := baseA + na - 1
	a[dest] = a[pa]
	dest--
	pa--
	na--
	if na == 0 {
		goto succeed
	}
	if nb == 1 {
		goto copyA
	}
	for mg := ms.minGallop; ; {
		acount, bcount := 0, 0
		for {
			if ms.lt(tmp[pb], a[pa]) {
				a[dest] = a[pa]
				dest--
				pa--
				acount++
				bcount = 0
				na--
				if na == 0 {
					goto succeed
				}
				if acount >= mg {
					break
				}
			} else {
				a[dest] = tmp[pb]
				dest--
				pb--
				bcount++
				acount = 0
				nb--
				if nb == 1 {
					goto copyA
				}
				if bcount >= mg {
					break
				}
			}
		}
		mg++
		for {
			if mg > 1 {
				mg--
			}
			ms.minGallop = mg
			k := ms.gallopRight(tmp[pb], a[baseA:baseA+na], na-1)
			k = na - k
			acount = k
			if k > 0 {
				dest -= k
				pa -= k
				copy(a[dest+1:dest+1+k], a[pa+1:pa+1+k])
				na -= k
				if na == 0 {
					goto succeed
				}
			}
			a[dest] = tmp[pb]
			dest--
			pb--
			nb--
			if nb == 1 {
				goto copyA
			}
			k = ms.gallopLeft(a[pa], tmp[:nb], nb-1)
			k = nb - k
			bcount = k
			if k > 0 {
				dest -= k
				pb -= k
				copy(a[dest+1:dest+1+k], tmp[pb+1:pb+1+k])
				nb -= k
				if nb == 1 {
					goto copyA
				}
				if nb == 0 {
					goto succeed
				}
			}
			a[dest] = a[pa]
			dest--
			pa--
			na--
			if na == 0 {
				goto succeed
			}
			if acount < minGallop && bcount < minGallop {
				break
			}
		}
		mg++
		ms.minGallop = mg
	}
succeed:
	if nb > 0 {
		copy(a[dest-(nb-1):dest+1], tmp[:nb])
	}
	return
copyA:
	// The first item of the second run belongs before what is left of
	// the first.
	copy(a[dest+1-na:dest+1], a[pa+1-na:pa+1])
	dest -= na
	pa -= na
	a[dest] = tmp[pb]
}
