; ============================================================================
; border-flash.s — a background border-color cycler for the Commodore 64
; ============================================================================
;
; Hijacks the KERNAL's IRQ vector ($0314/$0315) so that, on every 60 Hz
; system interrupt, we advance the border color and then chain back to the
; normal KERNAL handler ($EA31). Because we hand control back, all the usual
; housekeeping (keyboard scan, jiffy clock) still happens and BASIC keeps
; running — the flashing happens "in the background" after SYS returns.
;
; Build & run with u64ctl:
;     u64ctl asm examples/border-flash.s -o /tmp/border.prg   # assemble only
;     u64ctl run -host <U64-IP> examples/border-flash.s       # assemble + run
;
; To stop it from the C64, restore the stock vector:
;     POKE 788,49 : POKE 789,234          (i.e. $0314/$0315 -> $EA31)
; ============================================================================

.org $0801

; ---- BASIC stub:  10 SYS 2061  -------------------------------------------
; A one-line BASIC program so RUN / the U64 run_prg launcher jumps into our
; machine code. 2061 = $080D, the byte right after this stub.
        .word basicend          ; pointer to the next BASIC line
        .word 10                ; line number 10
        .byte $9e               ; SYS token
        .byte "2061"            ; argument, as PETSCII digits
        .byte 0                 ; end of BASIC line
basicend:
        .word 0                 ; end of BASIC program

; ---- constants ------------------------------------------------------------
KERNAL_IRQ = $ea31              ; stock IRQ continuation
VEC_LO     = $0314              ; IRQ vector, low byte
VEC_HI     = $0315              ; IRQ vector, high byte
BORDER     = $d020              ; VIC-II border color register
RELOAD     = 20                 ; frames between color changes (lower = faster)

; ---- entry point at $080D (SYS 2061) -------------------------------------
; Install our handler, then RTS back to BASIC.
install:
        sei                     ; block interrupts while we swap the vector
        lda #<irq
        sta VEC_LO
        lda #>irq
        sta VEC_HI
        lda #RELOAD
        sta counter
        cli                     ; interrupts back on — irq now runs each frame
        rts                     ; return to BASIC (the flasher keeps going)

; ---- our IRQ handler ------------------------------------------------------
; Runs ~60 times/second. Counts down RELOAD frames, then bumps the border.
irq:
        dec counter
        bne done                ; not time yet — leave the border alone
        lda #RELOAD
        sta counter             ; refill the frame counter
        inc BORDER              ; advance border color (VIC masks to 0..15)
done:
        jmp KERNAL_IRQ          ; chain to the KERNAL handler (keeps BASIC alive)

; ---- data -----------------------------------------------------------------
counter:
        .byte 0                 ; frames remaining until the next color change
