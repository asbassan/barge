func (b *Builder) LogLabel(instr *InstrLABEL)
{
    fmt.Fprintln(b.Err, %+CYANStep %d/%d: LABEL %s%%RESET, b.Step, b.StepMax, instr.Args[0])
}
