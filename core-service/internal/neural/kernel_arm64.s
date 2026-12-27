#include "textflag.h"

// The Go assembler has no names for these.
// fmla Vd.4S, Vn.4S, Vm.S[0]
#define FMLAS(m, n, d) WORD $(0x4F801000 | (m)<<16 | (n)<<5 | (d))
// fmul Vd.4S, Vn.4S, Vm.4S
#define FMUL(m, n, d) WORD $(0x6E20DC00 | (m)<<16 | (n)<<5 | (d))
// fadd Vd.4S, Vn.4S, Vm.4S
#define FADD(m, n, d) WORD $(0x4E20D400 | (m)<<16 | (n)<<5 | (d))
// scvtf Vd.4S, Vn.4S
#define SCVTF(n, d) WORD $(0x4E21D800 | (n)<<5 | (d))
// sxtl, sxtl2 from bytes to halves and from halves to words
#define SXTLB(n, d) WORD $(0x0F08A400 | (n)<<5 | (d))
#define SXTL2B(n, d) WORD $(0x4F08A400 | (n)<<5 | (d))
#define SXTLH(n, d) WORD $(0x0F10A400 | (n)<<5 | (d))
#define SXTL2H(n, d) WORD $(0x4F10A400 | (n)<<5 | (d))

// Row r of the sums is in V(16+4r) to V(19+4r); V0 to V3 hold the weights,
// V4 to V7 a value of x for each row. V8 to V15 stay untouched.
#define BYTES \
	VLD1.P 16(R1), [V4.B16] \
	SXTLB(4, 5) \
	SXTL2B(4, 6) \
	SXTLH(5, 0) \
	SXTL2H(5, 1) \
	SXTLH(6, 2) \
	SXTL2H(6, 3) \
	SCVTF(0, 0) \
	SCVTF(1, 1) \
	SCVTF(2, 2) \
	SCVTF(3, 3)

#define FLOATS VLD1.P 64(R1), [V0.S4, V1.S4, V2.S4, V3.S4]

#define ROW(x, a) \
	FMLAS(x, 0, a) \
	FMLAS(x, 1, a+1) \
	FMLAS(x, 2, a+2) \
	FMLAS(x, 3, a+3)

#define ZERO1 \
	VEOR V16.B16, V16.B16, V16.B16 \
	VEOR V17.B16, V17.B16, V17.B16 \
	VEOR V18.B16, V18.B16, V18.B16 \
	VEOR V19.B16, V19.B16, V19.B16

#define ZERO4 \
	ZERO1 \
	VEOR V20.B16, V20.B16, V20.B16 \
	VEOR V21.B16, V21.B16, V21.B16 \
	VEOR V22.B16, V22.B16, V22.B16 \
	VEOR V23.B16, V23.B16, V23.B16 \
	VEOR V24.B16, V24.B16, V24.B16 \
	VEOR V25.B16, V25.B16, V25.B16 \
	VEOR V26.B16, V26.B16, V26.B16 \
	VEOR V27.B16, V27.B16, V27.B16 \
	VEOR V28.B16, V28.B16, V28.B16 \
	VEOR V29.B16, V29.B16, V29.B16 \
	VEOR V30.B16, V30.B16, V30.B16 \
	VEOR V31.B16, V31.B16, V31.B16

#define SCALE(a) \
	FMUL(4, a, a) \
	FMUL(5, a+1, a+1) \
	FMUL(6, a+2, a+2) \
	FMUL(7, a+3, a+3)

#define ADDTO(a) \
	VLD1 (R5), [V0.S4, V1.S4, V2.S4, V3.S4] \
	FADD(a, 0, 0) \
	FADD(a+1, 1, 1) \
	FADD(a+2, 2, 2) \
	FADD(a+3, 3, 3) \
	VST1 [V0.S4, V1.S4, V2.S4, V3.S4], (R5)

#define ROWS4 \
	FMOVS.P 4(R3), F4 \
	FMOVS.P 4(R8), F5 \
	FMOVS.P 4(R9), F6 \
	FMOVS.P 4(R10), F7 \
	ROW(4, 16) \
	ROW(5, 20) \
	ROW(6, 24) \
	ROW(7, 28)

// func float1NEON(n int, w, x, y *float32)
TEXT ·float1NEON(SB), NOSPLIT, $0-32
	MOVD n+0(FP), R0
	MOVD w+8(FP), R1
	MOVD x+16(FP), R3
	MOVD y+24(FP), R5
	ZERO1
	CBZ R0, done
loop:
	FLOATS
	FMOVS.P 4(R3), F4
	ROW(4, 16)
	SUBS $1, R0
	BNE loop
done:
	ADDTO(16)
	RET

// func float4NEON(n int, w, x *float32, xs int, y *float32, ys int)
TEXT ·float4NEON(SB), NOSPLIT, $0-48
	MOVD n+0(FP), R0
	MOVD w+8(FP), R1
	MOVD x+16(FP), R3
	MOVD xs+24(FP), R4
	MOVD y+32(FP), R5
	MOVD ys+40(FP), R6
	LSL $2, R4
	LSL $2, R6
	ADD R4, R3, R8
	ADD R4, R8, R9
	ADD R4, R9, R10
	ZERO4
	CBZ R0, done
loop:
	FLOATS
	ROWS4
	SUBS $1, R0
	BNE loop
done:
	ADDTO(16)
	ADD R6, R5
	ADDTO(20)
	ADD R6, R5
	ADDTO(24)
	ADD R6, R5
	ADDTO(28)
	RET

// func byte1NEON(n int, w *int8, scale, x, y *float32)
TEXT ·byte1NEON(SB), NOSPLIT, $0-40
	MOVD n+0(FP), R0
	MOVD w+8(FP), R1
	MOVD scale+16(FP), R2
	MOVD x+24(FP), R3
	MOVD y+32(FP), R5
	ZERO1
	CBZ R0, done
loop:
	BYTES
	FMOVS.P 4(R3), F4
	ROW(4, 16)
	SUBS $1, R0
	BNE loop
done:
	VLD1 (R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	SCALE(16)
	ADDTO(16)
	RET

// func byte4NEON(n int, w *int8, scale, x *float32, xs int, y *float32, ys int)
TEXT ·byte4NEON(SB), NOSPLIT, $0-56
	MOVD n+0(FP), R0
	MOVD w+8(FP), R1
	MOVD scale+16(FP), R2
	MOVD x+24(FP), R3
	MOVD xs+32(FP), R4
	MOVD y+40(FP), R5
	MOVD ys+48(FP), R6
	LSL $2, R4
	LSL $2, R6
	ADD R4, R3, R8
	ADD R4, R8, R9
	ADD R4, R9, R10
	ZERO4
	CBZ R0, done
loop:
	BYTES
	ROWS4
	SUBS $1, R0
	BNE loop
done:
	VLD1 (R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	SCALE(16)
	SCALE(20)
	SCALE(24)
	SCALE(28)
	ADDTO(16)
	ADD R6, R5
	ADDTO(20)
	ADD R6, R5
	ADDTO(24)
	ADD R6, R5
	ADDTO(28)
	RET

// func eachNEON(n int, w, x *float32, xs int, y *float32)
TEXT ·eachNEON(SB), NOSPLIT, $0-40
	MOVD n+0(FP), R0
	MOVD w+8(FP), R1
	MOVD x+16(FP), R3
	MOVD xs+24(FP), R4
	MOVD y+32(FP), R5
	LSL $2, R4
	VLD1 (R5), [V16.S4, V17.S4, V18.S4, V19.S4]
	CBZ R0, done
loop:
	FLOATS
	VLD1 (R3), [V4.S4, V5.S4, V6.S4, V7.S4]
	VFMLA V4.S4, V0.S4, V16.S4
	VFMLA V5.S4, V1.S4, V17.S4
	VFMLA V6.S4, V2.S4, V18.S4
	VFMLA V7.S4, V3.S4, V19.S4
	ADD R4, R3
	SUBS $1, R0
	BNE loop
done:
	VST1 [V16.S4, V17.S4, V18.S4, V19.S4], (R5)
	RET
