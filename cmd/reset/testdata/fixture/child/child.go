package child

// generate:reset
type Child struct {
	Value  int
	Values []int
}

type Custom struct {
	Value      int
	ResetCalls int
}

func (c *Custom) Reset() {
	c.Value = 0
	c.ResetCalls++
}
