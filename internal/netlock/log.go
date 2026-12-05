package netlock

import "log"

func logf(format string, args ...any) { log.Printf("netlock: "+format, args...) }
