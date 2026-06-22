func (p *Parser) ParseInstruction(lexer *token.Lexer) (*Instr, error) {
    instr := &Instr{}

    switch token.Type(lexer.Peek(0)) {
        case "FROM":
            instr = &InstrFROM{
                Args: p.ParseArgs(lexer)
            }

        case "LABEL", "label":
            instr.Type = InstrLABEL

        // ... snip ...
    }

    return &instr, nil
}
