# Read df -P output. Exit 1 on a capacity warning and 2 if no reading is available.
NR > 1 && $3 ~ /^[0-9]+$/ && $4 ~ /^[0-9]+$/ && $3 + $4 > 0 {
    seen++
    available = 100 * $4 / ($3 + $4)
    if (available < 20) {
        printf "Disk capacity warning: %.1f%% available on %s\n", available, $6
        warning = 1
    }
}
END {
    if (!seen) {
        print "Disk capacity reading unavailable"
        exit 2
    }
    exit warning
}
