// call_arm64.s holds the C calls of the Objective-C bridge. Each function
// here runs only on a macOS arm64 host.

#include "textflag.h"

// func callOnStack(c *ccall)
//
// Calls c.fn with the C calling convention on the stack that c.stack names.
// A goroutine stack is too small for AppKit, so the call must not run there.
// R19 and R20 are callee-saved in C, so they keep c and the Go stack pointer
// across the call. The offsets match the ccall struct in bridge_arm64.go.
TEXT ·callOnStack(SB),NOSPLIT,$0-8
	MOVD	c+0(FP), R19
	MOVD	RSP, R20
	MOVD	144(R19), R9
	MOVD	R9, RSP
	MOVD	0(R19), R12
	MOVD	8(R19), R0
	MOVD	16(R19), R1
	MOVD	24(R19), R2
	MOVD	32(R19), R3
	MOVD	40(R19), R4
	MOVD	48(R19), R5
	MOVD	56(R19), R6
	MOVD	64(R19), R7
	FMOVD	72(R19), F0
	FMOVD	80(R19), F1
	FMOVD	88(R19), F2
	FMOVD	96(R19), F3
	BL	(R12)
	MOVD	R20, RSP
	MOVD	R0, 136(R19)
	FMOVD	F0, 104(R19)
	FMOVD	F1, 112(R19)
	FMOVD	F2, 120(R19)
	FMOVD	F3, 128(R19)
	RET

// void mainCallStub(void *c)
//
// The work function that MainSend gives to dispatch_sync_f. libdispatch calls
// it on the main thread as plain C, with a ccall. It runs that call on the
// stack of the main thread and stores the results. It loads no Go variable,
// so it does not touch R27.
TEXT ·mainCallStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$32, RSP
	MOVD	R19, 0(RSP)
	MOVD	R29, 8(RSP)
	MOVD	R30, 16(RSP)
	MOVD	R0, R19
	MOVD	0(R19), R12
	MOVD	8(R19), R0
	MOVD	16(R19), R1
	MOVD	24(R19), R2
	MOVD	32(R19), R3
	MOVD	40(R19), R4
	MOVD	48(R19), R5
	MOVD	56(R19), R6
	MOVD	64(R19), R7
	FMOVD	72(R19), F0
	FMOVD	80(R19), F1
	FMOVD	88(R19), F2
	FMOVD	96(R19), F3
	BL	(R12)
	MOVD	R0, 136(R19)
	FMOVD	F0, 104(R19)
	FMOVD	F1, 112(R19)
	FMOVD	F2, 120(R19)
	FMOVD	F3, 128(R19)
	MOVD	0(RSP), R19
	MOVD	8(RSP), R29
	MOVD	16(RSP), R30
	ADD	$32, RSP
	RET

// func mainCallStubAddr() uintptr
TEXT ·mainCallStubAddr(SB),NOSPLIT,$0-8
	MOVD	$·mainCallStub(SB), R0
	MOVD	R0, ret+0(FP)
	RET

// void cardMouseStub(id self, SEL _cmd, NSEvent *event)
//
// Every mouse method of the card view. It writes 32 bytes to the card pipe:
// the selector, the view, then the x and the y of the event in the window.
TEXT ·cardMouseStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$64, RSP
	MOVD	R29, 32(RSP)
	MOVD	R30, 40(RSP)
	MOVD	R27, 48(RSP)
	MOVD	R1, 0(RSP)
	MOVD	R0, 8(RSP)
	MOVD	R2, R0
	MOVD	·stubSelLocation(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	FMOVD	F0, 16(RSP)
	FMOVD	F1, 24(RSP)
	MOVD	·stubCardFD(SB), R0
	MOVD	RSP, R1
	MOVD	$32, R2
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	32(RSP), R29
	MOVD	40(RSP), R30
	MOVD	48(RSP), R27
	ADD	$64, RSP
	RET

// func cardStubAddrs() (mouse, yes uintptr)
//
// The card view answers YES with notePresentStub.
TEXT ·cardStubAddrs(SB),NOSPLIT,$0-16
	MOVD	$·cardMouseStub(SB), R0
	MOVD	R0, mouse+0(FP)
	MOVD	$·notePresentStub(SB), R0
	MOVD	R0, yes+8(FP)
	RET

// void actionStub(id self, SEL _cmd, id sender)
//
// The method that every menu item calls on a click. AppKit calls it on the
// main thread as plain C, so it must not enter Go. It asks the sender for its
// tag and writes that tag, 8 bytes, to the action pipe. A goroutine reads the
// pipe. The words it loads are set once, before the class is registered.
//
// The assembler loads a Go variable through R27. C keeps R27 across a call,
// so every stub here saves R27 before its first load and restores it.
TEXT ·actionStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$48, RSP
	MOVD	R19, 16(RSP)
	MOVD	R29, 24(RSP)
	MOVD	R30, 32(RSP)
	MOVD	R27, 40(RSP)
	MOVD	R2, R0
	MOVD	·stubSelTag(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	R0, 0(RSP)
	MOVD	·stubFD(SB), R0
	MOVD	RSP, R1
	MOVD	$8, R2
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	16(RSP), R19
	MOVD	24(RSP), R29
	MOVD	32(RSP), R30
	MOVD	40(RSP), R27
	ADD	$48, RSP
	RET

// func actionStubAddr() uintptr
//
// Go code that takes the value of actionStub gets a Go wrapper. C needs the
// address of the raw function, and only assembly can name that.
TEXT ·actionStubAddr(SB),NOSPLIT,$0-8
	MOVD	$·actionStub(SB), R0
	MOVD	R0, ret+0(FP)
	RET

// NSString *bundleIDStub(NSBundle *self, SEL _cmd)
//
// Replaces -[NSBundle bundleIdentifier]. The main bundle answers with the
// identifier in stubBundleID. Every other bundle gets the original method.
TEXT ·bundleIDStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$16, RSP
	MOVD	R27, 0(RSP)
	MOVD	·stubMainBundle(SB), R9
	MOVD	·stubBundleID(SB), R10
	MOVD	·stubBundleIDOrig(SB), R12
	MOVD	0(RSP), R27
	ADD	$16, RSP
	CMP	R9, R0
	BNE	original
	MOVD	R10, R0
	RET
original:
	JMP	(R12)

// func bundleIDStubAddr() uintptr
TEXT ·bundleIDStubAddr(SB),NOSPLIT,$0-8
	MOVD	$·bundleIDStub(SB), R0
	MOVD	R0, ret+0(FP)
	RET

// void noteActivatedStub(id self, SEL _cmd, id center, id notification)
//
// The delegate method for a click on a notification. It writes 16 bytes to
// the notification pipe: the activation type, then the hash of the
// notification's identifier.
TEXT ·noteActivatedStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$64, RSP
	MOVD	R19, 16(RSP)
	MOVD	R20, 24(RSP)
	MOVD	R29, 32(RSP)
	MOVD	R30, 40(RSP)
	MOVD	R27, 48(RSP)
	MOVD	R3, R19
	MOVD	R19, R0
	MOVD	·stubSelActivationType(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	R0, R20
	MOVD	R19, R0
	MOVD	·stubSelIdentifier(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	·stubSelHash(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	R20, 0(RSP)
	MOVD	R0, 8(RSP)
	MOVD	·stubNoteFD(SB), R0
	MOVD	RSP, R1
	MOVD	$16, R2
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	16(RSP), R19
	MOVD	24(RSP), R20
	MOVD	32(RSP), R29
	MOVD	40(RSP), R30
	MOVD	48(RSP), R27
	ADD	$64, RSP
	RET

// void noteDeliveredStub(id self, SEL _cmd, id center, id notification)
//
// The delegate method for a notification that the system showed. It writes
// the same record as noteActivatedStub, with noteDelivered as the type.
TEXT ·noteDeliveredStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$64, RSP
	MOVD	R19, 16(RSP)
	MOVD	R29, 32(RSP)
	MOVD	R30, 40(RSP)
	MOVD	R27, 48(RSP)
	MOVD	R3, R0
	MOVD	·stubSelIdentifier(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	·stubSelHash(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	$100, R9
	MOVD	R9, 0(RSP)
	MOVD	R0, 8(RSP)
	MOVD	·stubNoteFD(SB), R0
	MOVD	RSP, R1
	MOVD	$16, R2
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	16(RSP), R19
	MOVD	32(RSP), R29
	MOVD	40(RSP), R30
	MOVD	48(RSP), R27
	ADD	$64, RSP
	RET

// BOOL notePresentStub(id self, SEL _cmd, id center, id notification)
//
// The delegate method that lets a notification show while beacon is the
// active application.
TEXT ·notePresentStub(SB),NOSPLIT|NOFRAME,$0
	MOVD	$1, R0
	RET

// void exceptionStub(NSException *exception)
//
// The handler for an Objective-C exception that nothing caught. AppKit
// aborts the process after it, and the abort alone names no cause. The stub
// writes the exception's name and reason to standard error.
TEXT ·exceptionStub(SB),NOSPLIT|NOFRAME,$0
	SUB	$48, RSP
	MOVD	R19, 16(RSP)
	MOVD	R20, 24(RSP)
	MOVD	R29, 32(RSP)
	MOVD	R30, 40(RSP)
	MOVD	R27, 0(RSP)
	MOVD	R0, R20
	MOVD	·stubSelDescription(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	·stubSelUTF8String(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	R0, R19
	MOVD	·stubStrlen(SB), R12
	BL	(R12)
	MOVD	R0, R2
	MOVD	R19, R1
	MOVD	$2, R0
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	R20, R0
	MOVD	·stubSelName(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	·stubSelUTF8String(SB), R1
	MOVD	·stubMsgSend(SB), R12
	BL	(R12)
	MOVD	R0, R19
	MOVD	·stubStrlen(SB), R12
	BL	(R12)
	MOVD	R0, R2
	MOVD	R19, R1
	MOVD	$2, R0
	MOVD	·stubWrite(SB), R12
	BL	(R12)
	MOVD	16(RSP), R19
	MOVD	24(RSP), R20
	MOVD	32(RSP), R29
	MOVD	40(RSP), R30
	MOVD	0(RSP), R27
	ADD	$48, RSP
	RET

// func exceptionStubAddr() uintptr
TEXT ·exceptionStubAddr(SB),NOSPLIT,$0-8
	MOVD	$·exceptionStub(SB), R0
	MOVD	R0, ret+0(FP)
	RET

// func noteStubAddrs() (activated, delivered, present uintptr)
TEXT ·noteStubAddrs(SB),NOSPLIT,$0-24
	MOVD	$·noteActivatedStub(SB), R0
	MOVD	R0, activated+0(FP)
	MOVD	$·noteDeliveredStub(SB), R0
	MOVD	R0, delivered+8(FP)
	MOVD	$·notePresentStub(SB), R0
	MOVD	R0, present+16(FP)
	RET
