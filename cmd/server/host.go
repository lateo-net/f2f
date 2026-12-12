package main

// readLoad is the 1-minute load average and the number of CPUs.
// ok is false when the operating system does not report a load average.
// Tests replace it; the process uses detectLoad.
var readLoad = detectLoad

// readDisk is the free and total space of the volume that holds path.
// ok is false when the operating system does not say.
// Tests replace it; the process uses detectDisk.
var readDisk = detectDisk
