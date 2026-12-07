//go:build darwin && (amd64 || arm64)

#include "textflag.h"

TEXT mihari_proc_pidpath_trampoline<>(SB),NOSPLIT,$0-0
 JMP mihari_proc_pidpath(SB)
GLOBL ·libcTrafficProcPathAddr(SB), RODATA, $8
DATA ·libcTrafficProcPathAddr(SB)/8, $mihari_proc_pidpath_trampoline<>(SB)
