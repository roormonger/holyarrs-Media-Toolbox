package pipeline

// lowPriority leaves the command as it is: the sandbox lets a plugin start no
// system program, nice included.
func lowPriority(name string, args []string) (string, []string) { return name, args }
