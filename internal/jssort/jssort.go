// Package jssort ports the V8 TimSort ordering used by rust-anything's src/js_sort.rs.
package jssort

// Sort orders items with a JS-style numeric comparator, treating NaN as 0.
// The merge/insertion sequence follows V8 TimSort so contradictory comparators
// produce the same order as the source implementation.
func Sort[T any](items []T, compare func(a, b *T) float64) {
	n := len(items)
	if n < 2 {
		return
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	ts := &timSort{minGallop: 7, cmp: func(a, b int) float64 {
		v := compare(&items[a], &items[b])
		if v != v {
			return 0
		}
		return v
	}}
	ts.sort(order)
	placed := make([]bool, n)
	for start := 0; start < n; start++ {
		if placed[start] {
			continue
		}
		i := start
		for {
			placed[i] = true
			j := order[i]
			if j == start {
				break
			}
			items[i], items[j] = items[j], items[i]
			i = j
		}
	}
}

const minGallop = 7

type timSort struct {
	cmp       func(int, int) float64
	minGallop int
	runs      [][2]int
}

func (t *timSort) lt(a, b int) bool { return t.cmp(a, b) < 0 }

func (t *timSort) sort(a []int) {
	n := len(a)
	minRun := 0
	for x := n; x >= 64; x >>= 1 {
		minRun |= x & 1
	}
	// The source computes: r |= n & 1; n >>= 1; then n + r.
	r := 0
	for x := n; x >= 64; x >>= 1 {
		r |= x & 1
	}
	minRun = (n >> 0)
	// Recompute exactly as the Rust loop (it mutates n).
	x := n
	for x >= 64 {
		r |= x & 1
		x >>= 1
	}
	minRun = x + r
	low, remaining := 0, n
	for remaining != 0 {
		run := t.countRun(a, low, low+remaining)
		if run < minRun {
			forced := minRun
			if forced > remaining {
				forced = remaining
			}
			t.binaryInsertion(a, low, low+run, low+forced)
			run = forced
		}
		t.runs = append(t.runs, [2]int{low, run})
		t.mergeCollapse(a)
		low += run
		remaining -= run
	}
	for len(t.runs) > 1 {
		i := len(t.runs) - 2
		if i > 0 && t.runs[i-1][1] < t.runs[i+1][1] {
			i--
		}
		t.mergeAt(a, i)
	}
}

func (t *timSort) countRun(a []int, first, high int) int {
	low := first + 1
	if low == high {
		return 1
	}
	run := 2
	descending := t.lt(a[low], a[low-1])
	previous := a[low]
	for i := low + 1; i < high; i++ {
		current := a[i]
		less := t.lt(current, previous)
		if descending != less {
			break
		}
		previous = current
		run++
	}
	if descending {
		for i, j := first, first+run-1; i < j; i, j = i+1, j-1 {
			a[i], a[j] = a[j], a[i]
		}
	}
	return run
}

func (t *timSort) binaryInsertion(a []int, low, start, high int) {
	if low == start {
		start++
	}
	for at := start; at < high; at++ {
		pivot := a[at]
		left, right := low, at
		for left < right {
			mid := left + ((right - left) >> 1)
			if t.lt(pivot, a[mid]) {
				right = mid
			} else {
				left = mid + 1
			}
		}
		copy(a[left+1:at+1], a[left:at])
		a[left] = pivot
	}
}

func (t *timSort) invariant(n int) bool { return n < 2 || t.runs[n-2][1] > t.runs[n-1][1]+t.runs[n][1] }

func (t *timSort) mergeCollapse(a []int) {
	for len(t.runs) > 1 {
		n := len(t.runs) - 2
		if !t.invariant(n+1) || !t.invariant(n) {
			if t.runs[n-1][1] < t.runs[n+1][1] {
				n--
			}
			t.mergeAt(a, n)
		} else if t.runs[n][1] <= t.runs[n+1][1] {
			t.mergeAt(a, n)
		} else {
			break
		}
	}
}

func (t *timSort) mergeAt(a []int, i int) {
	baseA, lenA := t.runs[i][0], t.runs[i][1]
	baseB, lenB := t.runs[i+1][0], t.runs[i+1][1]
	t.runs[i][1] = lenA + lenB
	t.runs = append(t.runs[:i+1], t.runs[i+2:]...)
	k := t.gallopRight(a, a[baseB], baseA, lenA, 0)
	baseA += k
	lenA -= k
	if lenA == 0 {
		return
	}
	lenB = t.gallopLeft(a, a[baseA+lenA-1], baseB, lenB, lenB-1)
	if lenB == 0 {
		return
	}
	if lenA <= lenB {
		t.mergeLow(a, baseA, lenA, baseB, lenB)
	} else {
		t.mergeHigh(a, baseA, lenA, baseB, lenB)
	}
}

func (t *timSort) gallopLeft(a []int, key, base, length, hint int) int {
	last, offset := 0, 1
	var lo, hi int
	if t.lt(a[base+hint], key) {
		max := length - hint
		for offset < max {
			if !t.lt(a[base+hint+offset], key) {
				break
			}
			last = offset
			offset = (offset << 1) + 1
		}
		if offset > max {
			offset = max
		}
		lo = last + hint + 1
		hi = offset + hint
	} else {
		max := hint + 1
		for offset < max {
			if t.lt(a[base+hint-offset], key) {
				break
			}
			last = offset
			offset = (offset << 1) + 1
		}
		if offset > max {
			offset = max
		}
		lo = hint + 1 - offset
		hi = hint - last
	}
	for lo < hi {
		m := lo + ((hi - lo) >> 1)
		if t.lt(a[base+m], key) {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return hi
}

func (t *timSort) gallopRight(a []int, key, base, length, hint int) int {
	last, offset := 0, 1
	var lo, hi int
	if t.lt(key, a[base+hint]) {
		max := hint + 1
		for offset < max {
			if !t.lt(key, a[base+hint-offset]) {
				break
			}
			last = offset
			offset = (offset << 1) + 1
		}
		if offset > max {
			offset = max
		}
		lo = hint + 1 - offset
		hi = hint - last
	} else {
		max := length - hint
		for offset < max {
			if t.lt(key, a[base+hint+offset]) {
				break
			}
			last = offset
			offset = (offset << 1) + 1
		}
		if offset > max {
			offset = max
		}
		lo = last + hint + 1
		hi = offset + hint
	}
	for lo < hi {
		m := lo + ((hi - lo) >> 1)
		if t.lt(key, a[base+m]) {
			hi = m
		} else {
			lo = m + 1
		}
	}
	return hi
}

func (t *timSort) mergeLow(a []int, baseA, lenA, baseB, lenB int) {
	tmp := append([]int{}, a[baseA:baseA+lenA]...)
	dest, ct, cb := baseA, 0, baseB
	a[dest] = a[cb]
	dest++
	cb++
	lenB--
	end := 0 // 0 done, 1 copy last
	if lenB == 0 {
		end = 0
	} else if lenA == 1 {
		end = 1
	} else {
		for end == 0 {
			winsA, winsB := 0, 0
			for {
				if t.lt(a[cb], tmp[ct]) {
					a[dest] = a[cb]
					dest++
					cb++
					winsB++
					lenB--
					winsA = 0
					if lenB == 0 {
						end = 0
						break
					}
					if winsB >= t.minGallop {
						break
					}
				} else {
					a[dest] = tmp[ct]
					dest++
					ct++
					winsA++
					lenA--
					winsB = 0
					if lenA == 1 {
						end = 1
						break
					}
					if winsA >= t.minGallop {
						break
					}
				}
			}
			if end != 0 {
				break
			}
			t.minGallop++
			first := true
			for winsA >= minGallop || winsB >= minGallop || first {
				first = false
				if t.minGallop > 1 {
					t.minGallop--
				}
				winsA = t.gallopRight(tmp, a[cb], ct, lenA, 0)
				if winsA > 0 {
					copy(a[dest:dest+winsA], tmp[ct:ct+winsA])
					dest += winsA
					ct += winsA
					lenA -= winsA
					if lenA == 1 {
						end = 1
						break
					}
					if lenA == 0 {
						end = 0
						break
					}
				}
				a[dest] = a[cb]
				dest++
				cb++
				lenB--
				if lenB == 0 {
					end = 0
					break
				}
				winsB = t.gallopLeft(a, tmp[ct], cb, lenB, 0)
				if winsB > 0 {
					copy(a[dest:dest+winsB], a[cb:cb+winsB])
					dest += winsB
					cb += winsB
					lenB -= winsB
					if lenB == 0 {
						end = 0
						break
					}
				}
				a[dest] = tmp[ct]
				dest++
				ct++
				lenA--
				if lenA == 1 {
					end = 1
					break
				}
			}
			if end != 0 {
				break
			}
			t.minGallop++
		}
	}
	if end == 0 {
		copy(a[dest:dest+lenA], tmp[ct:ct+lenA])
	} else {
		copy(a[dest:dest+lenB], a[cb:cb+lenB])
		a[dest+lenB] = tmp[ct]
	}
}

func (t *timSort) mergeHigh(a []int, baseA, lenA, baseB, lenB int) {
	tmp := append([]int{}, a[baseB:baseB+lenB]...)
	dest := baseB + lenB - 1
	ct := lenB - 1
	ca := baseA + lenA - 1
	a[dest] = a[ca]
	dest--
	ca--
	lenA--
	end := 0
	if lenA == 0 {
		end = 0
	} else if lenB == 1 {
		end = 1
	} else {
		for end == 0 {
			winsA, winsB := 0, 0
			for {
				if t.lt(tmp[ct], a[ca]) {
					a[dest] = a[ca]
					dest--
					ca--
					winsA++
					lenA--
					winsB = 0
					if lenA == 0 {
						end = 0
						break
					}
					if winsA >= t.minGallop {
						break
					}
				} else {
					a[dest] = tmp[ct]
					dest--
					ct--
					winsB++
					lenB--
					winsA = 0
					if lenB == 1 {
						end = 1
						break
					}
					if winsB >= t.minGallop {
						break
					}
				}
			}
			if end != 0 {
				break
			}
			t.minGallop++
			first := true
			for winsA >= minGallop || winsB >= minGallop || first {
				first = false
				if t.minGallop > 1 {
					t.minGallop--
				}
				k := t.gallopRight(a, tmp[ct], baseA, lenA, lenA-1)
				winsA = lenA - k
				if winsA > 0 {
					dest -= winsA
					ca -= winsA
					copy(a[dest+1:dest+1+winsA], a[ca+1:ca+1+winsA])
					lenA -= winsA
					if lenA == 0 {
						end = 0
						break
					}
				}
				a[dest] = tmp[ct]
				dest--
				ct--
				lenB--
				if lenB == 1 {
					end = 1
					break
				}
				k = t.gallopLeft(tmp, a[ca], 0, lenB, lenB-1)
				winsB = lenB - k
				if winsB > 0 {
					dest -= winsB
					ct -= winsB
					copy(a[dest+1:dest+1+winsB], tmp[ct+1:ct+1+winsB])
					lenB -= winsB
					if lenB == 1 {
						end = 1
						break
					}
					if lenB == 0 {
						end = 0
						break
					}
				}
				a[dest] = a[ca]
				dest--
				ca--
				lenA--
				if lenA == 0 {
					end = 0
					break
				}
			}
			if end != 0 {
				break
			}
			t.minGallop++
		}
	}
	if end == 0 {
		if lenB > 0 {
			dest -= lenB - 1
			copy(a[dest:dest+lenB], tmp[:lenB])
		}
	} else {
		dest -= lenA
		ca -= lenA
		copy(a[dest+1:dest+1+lenA], a[ca+1:ca+1+lenA])
		a[dest] = tmp[ct]
	}
}
