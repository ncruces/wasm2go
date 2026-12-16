package libc

import "time"

func localtime_r(timer, buf sptr_t) sptr_t {
	t := load64(memory, cptr_t(timer))
	storetime_r(memory[uptr_t(buf):], time.Unix(int64(t), 0))
	return buf
}

func gmtime_r(timer, buf sptr_t) sptr_t {
	t := load64(memory, cptr_t(timer))
	storetime_r(memory[uptr_t(buf):], time.Unix(int64(t), 0).UTC())
	return buf
}

func storetime_r(buf []byte, t time.Time) {
	const (
		tm_sec cptr_t = iota * 4
		tm_min
		tm_hour
		tm_mday
		tm_mon
		tm_year
		tm_wday
		tm_yday
		tm_isdst
		tm_gmtoff cptr_t = (tm_isdst + 4 + ptr_size - 1) &^ (ptr_size - 1)
		tm_zone   cptr_t = (tm_gmtoff + ptr_size)
	)
	var isdst uint32
	if t.IsDST() {
		isdst = 1
	}
	_, zone := t.Zone()

	// https://pubs.opengroup.org/onlinepubs/9799919799/basedefs/time.h.html
	store32(buf, tm_sec, uint32(t.Second()))
	store32(buf, tm_min, uint32(t.Minute()))
	store32(buf, tm_hour, uint32(t.Hour()))
	store32(buf, tm_mday, uint32(t.Day()))
	store32(buf, tm_mon, uint32(t.Month()-time.January))
	store32(buf, tm_year, uint32(t.Year()-1900))
	store32(buf, tm_wday, uint32(t.Weekday()-time.Sunday))
	store32(buf, tm_yday, uint32(t.YearDay()-1))
	store32(buf, tm_isdst, isdst)
	storeptr(buf, tm_gmtoff, uptr_t(zone))
	storeptr(buf, tm_zone, 0)
}

func gettimeofday(arg, _ sptr_t) int32 {
	if arg != 0 {
		const (
			tv_sec  cptr_t = 0
			tv_usec cptr_t = 8
		)
		buf := memory[uptr_t(arg):]
		now := time.Now()
		store64(buf, tv_sec, uint64(now.Unix()))
		storeptr(buf, tv_usec, uptr_t(now.Nanosecond()/1000))
	}
	return 0
}
