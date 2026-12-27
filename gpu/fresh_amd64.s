//go:build windows || !cgo

#include "textflag.h"

// func dropLines(from unsafe.Pointer, size uintptr)
TEXT ·dropLines(SB), NOSPLIT, $0-16
	MOVQ from+0(FP), AX
	MOVQ size+8(FP), CX
	ADDQ AX, CX
	ANDQ $~63, AX
	MFENCE

next:
	CMPQ AX, CX
	JAE  done
	CLFLUSH (AX)
	ADDQ $64, AX
	JMP  next

done:
	MFENCE
	RET
