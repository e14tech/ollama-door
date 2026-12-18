package term

// findCPR looks for ESC [ rows ; cols R in b.
// found is true when a complete report is present. complete is the same
// as found; it exists so a partial ESC[... prefix can be distinguished
// from "no ESC at all" by the caller if needed. start and end are the
// slice of the report itself. Bytes outside that slice are leftover.
func findCPR(b []byte) (rows, cols, start, end int, found, complete bool) {
	for i := 0; i < len(b); i++ {
		if b[i] != 0x1b {
			continue
		}
		if i+1 >= len(b) {
			return 0, 0, i, len(b), false, false
		}
		if b[i+1] != '[' {
			continue
		}
		j := i + 2
		if j < len(b) && b[j] == '?' {
			j++
		}
		r, next, ok, partial := parseDigits(b, j)
		if partial {
			return 0, 0, i, len(b), false, false
		}
		if !ok || next >= len(b) || b[next] != ';' {
			if ok && next >= len(b) {
				return 0, 0, i, len(b), false, false
			}
			continue
		}
		c, next2, ok2, partial2 := parseDigits(b, next+1)
		if partial2 {
			return 0, 0, i, len(b), false, false
		}
		if !ok2 {
			continue
		}
		if next2 >= len(b) {
			return 0, 0, i, len(b), false, false
		}
		if b[next2] != 'R' {
			continue
		}
		return r, c, i, next2 + 1, true, true
	}
	return 0, 0, 0, 0, false, false
}

func parseDigits(b []byte, i int) (n int, next int, ok bool, partial bool) {
	if i >= len(b) {
		return 0, i, false, true
	}
	if b[i] < '0' || b[i] > '9' {
		return 0, i, false, false
	}
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		n = n*10 + int(b[i]-'0')
		if n > 100000 {
			return 0, i, false, false
		}
		i++
	}
	if i >= len(b) {
		// Digits ran to the end of the buffer. The report may still grow.
		return n, i, true, true
	}
	return n, i, true, false
}
