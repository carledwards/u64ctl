; ============================================================================
; sprite-anim.s — a two-frame shape animation by swapping the sprite pointer
; ============================================================================
;
; A real frame animation: TWO 24x21 bitmaps live in two VIC blocks, and the
; IRQ flips sprite 0's data pointer ($07F8) between them. The two frames are
; a face with eyes open / eyes closed, so the sprite blinks while it moves.
;
; Two IRQ-gated tasks, same trick as sprite-bounce.s:
;     Horizontal travel   $D000 (+ bounce)      every frame
;     Frame swap (blink)   $07F8 (block 13<->14) every 12 frames
;
; Build & run with u64ctl:
;     u64ctl asm examples/sprite-anim.s -o /tmp/anim.prg
;     u64ctl run -host <U64-IP> examples/sprite-anim.s
;
; Stop it from the C64:  POKE 788,49 : POKE 789,234   (restore the vector)
; ============================================================================

.org $0801

; ---- BASIC stub:  10 SYS 2061  -------------------------------------------
        .word basicend
        .word 10
        .byte $9e
        .byte "2061"            ; -> $080D
        .byte 0
basicend:
        .word 0

; ---- constants ------------------------------------------------------------
KERNAL_IRQ = $ea31
VEC_LO     = $0314
VEC_HI     = $0315
SPRITE_PTR = $07f8              ; sprite 0 data pointer
RAM_A      = $0340              ; frame A destination (block 13)
RAM_B      = $0380              ; frame B destination (block 14)
BLOCK_A    = $0d                ; $0340 / 64
A_RELOAD   = 12                 ; frames between blink swaps

; ---- entry point at $080D (SYS 2061) -------------------------------------
install:
        sei

        ; copy frame A (63 bytes) into block 13, frame B into block 14.
        ; Both land in $0000-$3FFF so the VIC (bank 0) can see them.
        ldx #62
copyA:
        lda frameA,x
        sta RAM_A,x
        dex
        bpl copyA

        ldx #62
copyB:
        lda frameB,x
        sta RAM_B,x
        dex
        bpl copyB

        lda #BLOCK_A
        sta SPRITE_PTR          ; start on frame A

        ; position, color, plain single-color, enable sprite 0
        lda #$3c
        sta $d000               ; X = 60
        lda #$78
        sta $d001               ; Y = 120
        lda #$00
        sta $d010               ; X MSB = 0
        lda #$07
        sta $d027               ; color = yellow
        lda #$00
        sta $d017               ; Y-expand off
        sta $d01c               ; multicolor off
        sta $d01d               ; X-expand off
        lda #$01
        sta $d015               ; enable ONLY sprite 0

        ; init task state
        lda #$01
        sta dirX                ; start moving right
        lda #A_RELOAD
        sta a_count

        ; install our IRQ handler
        lda #<irq
        sta VEC_LO
        lda #>irq
        sta VEC_HI

        cli
        rts

; ---- IRQ handler ----------------------------------------------------------
irq:
        ; 1. move horizontally every frame, bounce at the edges -----------
        lda $d000
        clc
        adc dirX
        sta $d000
        cmp #$e6                ; right edge (230)?
        bcc chkLeft
        lda #$ff                ; head left
        sta dirX
        bne animate             ; always taken
chkLeft:
        cmp #$18                ; left edge (24)?
        bcs animate
        lda #$01                ; head right
        sta dirX

        ; 2. frame swap (blink) every Nth frame ----------------------------
        ; $0D xor $03 = $0E, and $0E xor $03 = $0D, so EOR #$03 toggles the
        ; sprite between block 13 (frame A) and block 14 (frame B).
animate:
        dec a_count
        bne done
        lda #A_RELOAD
        sta a_count
        lda SPRITE_PTR
        eor #$03
        sta SPRITE_PTR

        ; 3. hand off to the KERNAL ----------------------------------------
done:
        jmp KERNAL_IRQ

; ---- task state -----------------------------------------------------------
dirX:    .byte 0
a_count: .byte 0

; ---- frame A: eyes OPEN ---------------------------------------------------
frameA:
        .byte $00,$00,$00
        .byte $00,$7e,$00
        .byte $01,$ff,$80
        .byte $03,$ff,$c0
        .byte $07,$ff,$e0
        .byte $07,$ff,$e0
        .byte $0f,$ff,$f0
        .byte $0f,$7e,$f0       ; eyes open
        .byte $0f,$7e,$f0       ; eyes open
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$81,$f0       ; mouth
        .byte $07,$ff,$e0
        .byte $07,$ff,$e0
        .byte $03,$ff,$c0
        .byte $01,$ff,$80
        .byte $00,$7e,$00
        .byte $00,$00,$00
        .byte $00,$00,$00

; ---- frame B: eyes CLOSED (the two eye rows are filled in) ----------------
frameB:
        .byte $00,$00,$00
        .byte $00,$7e,$00
        .byte $01,$ff,$80
        .byte $03,$ff,$c0
        .byte $07,$ff,$e0
        .byte $07,$ff,$e0
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0       ; eyes closed
        .byte $0f,$ff,$f0       ; eyes closed
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$ff,$f0
        .byte $0f,$81,$f0       ; mouth
        .byte $07,$ff,$e0
        .byte $07,$ff,$e0
        .byte $03,$ff,$c0
        .byte $01,$ff,$80
        .byte $00,$7e,$00
        .byte $00,$00,$00
        .byte $00,$00,$00
