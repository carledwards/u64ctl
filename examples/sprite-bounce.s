; ============================================================================
; sprite-bounce.s — a bouncing, dancing sprite driven by the system IRQ
; ============================================================================
;
; Bolts TWO independent "tasks" onto the one 60 Hz KERNAL interrupt, each
; gated by its own countdown so they run at different rates:
;
;     Task              Touches                         Rate
;     ----------------  ------------------------------  ---------------
;     Horizontal travel $D000 (+ bounce at the edges)   every frame
;     Bob + pulse       $D001, $D017/$D01D via sintab   every 8 frames
;
; Like border-flash.s it hijacks the IRQ vector ($0314/$0315) and chains to
; the KERNAL handler ($EA31), so BASIC stays fully live the whole time.
;
; Build & run with u64ctl:
;     u64ctl asm examples/sprite-bounce.s -o /tmp/sprite.prg
;     u64ctl run -host <U64-IP> examples/sprite-bounce.s
;
; Stop it from the C64:  POKE 788,49 : POKE 789,234   (restore the vector)
; ============================================================================

.org $0801

; ---- BASIC stub:  10 SYS 2061  -------------------------------------------
        .word basicend
        .word 10
        .byte $9e               ; SYS token
        .byte "2061"            ; -> $080D
        .byte 0
basicend:
        .word 0

; ---- constants ------------------------------------------------------------
KERNAL_IRQ   = $ea31
VEC_LO       = $0314
VEC_HI       = $0315
SPRITE_PTR   = $07f8            ; sprite 0 data pointer (screen RAM + $3F8)
SPRITE_RAM   = $0340            ; bitmap destination (cassette buffer, bank 0)
SPRITE_BLOCK = $0d              ; $0340 / 64 = 13
A_RELOAD     = 8                ; frames between bob/pulse steps

; ---- entry point at $080D (SYS 2061) -------------------------------------
install:
        sei

        ; copy the 63-byte bitmap into $0340 (must be in $0000-$3FFF so the
        ; VIC, in default bank 0, can see it).
        ldx #62
copyspr:
        lda spritedata,x
        sta SPRITE_RAM,x
        dex
        bpl copyspr

        lda #SPRITE_BLOCK
        sta SPRITE_PTR          ; sprite 0 reads its shape from block 13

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

        ; initialise task state
        lda #$01
        sta dirX                ; start moving right (+1)
        lda #A_RELOAD
        sta a_count
        lda #$00
        sta sinidx

        ; install our IRQ handler
        lda #<irq
        sta VEC_LO
        lda #>irq
        sta VEC_HI

        cli
        rts                     ; back to BASIC; the tasks run in the IRQ

; ---- IRQ handler ----------------------------------------------------------
irq:
        ; 1. move horizontally every frame, bounce at the edges -----------
        lda $d000
        clc
        adc dirX                ; += step (+1, or $FF which acts as -1)
        sta $d000
        cmp #$e6                ; right edge (230)?
        bcc chkLeft
        lda #$ff                ; yes -> head left
        sta dirX
        bne animate             ; $FF != 0 -> always taken
chkLeft:
        cmp #$18                ; left edge (24)?
        bcs animate             ; X >= 24 -> keep going
        lda #$01                ; yes -> head right
        sta dirX

        ; 2. bob + pulse every Nth frame -----------------------------------
animate:
        dec a_count
        bne done
        lda #A_RELOAD
        sta a_count
        inc sinidx
        lda sinidx
        and #$0f                ; wrap 0..15
        sta sinidx
        tax
        lda sintab,x
        sta $d001               ; vertical "bob"
        lda $d017               ; pulse size: toggle Y-expand...
        eor #$01
        sta $d017
        sta $d01d               ; ...and X-expand together

        ; 3. hand off to the KERNAL ----------------------------------------
done:
        jmp KERNAL_IRQ

; ---- task state -----------------------------------------------------------
dirX:    .byte 0                ; +1 / $FF travel direction
a_count: .byte 0                ; bob/pulse countdown
sinidx:  .byte 0                ; index into sintab (0..15)

; ---- vertical bob table: 16 Y positions forming one up/down wave ---------
sintab:
        .byte 110, 106, 102, 100, 100, 102, 106, 110
        .byte 114, 118, 122, 124, 124, 122, 118, 114

; ---- sprite 0 bitmap: 24x21 pixels, 63 bytes (a smiley) ------------------
;        col 0-7   col 8-15  col 16-23
spritedata:
        .byte $00,$00,$00
        .byte $00,$7e,$00
        .byte $01,$ff,$80
        .byte $03,$ff,$c0
        .byte $07,$ff,$e0
        .byte $07,$ff,$e0
        .byte $0f,$ff,$f0
        .byte $0f,$7e,$f0       ; eyes
        .byte $0f,$7e,$f0       ; eyes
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
