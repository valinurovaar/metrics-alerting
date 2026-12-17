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

// HiddenValues exposes an array while keeping its element type private. It has
// no Reset method, so consumers must obtain each zero value without naming it.
type HiddenValues [2]hidden

type HiddenValuesAlias = HiddenValues

type HiddenPointers [2]*hidden

type hidden struct {
	number int
	text   string
	items  []int
	attrs  map[string]int
}

func NewHiddenValues() HiddenValues {
	return HiddenValues{
		{number: 1, text: "first", items: []int{1}, attrs: map[string]int{"first": 1}},
		{number: 2, text: "second", items: []int{2}, attrs: map[string]int{"second": 2}},
	}
}

func HiddenValuesAreZero(values HiddenValues) bool {
	for _, value := range values {
		if !hiddenIsZero(value) {
			return false
		}
	}
	return true
}

func NewHiddenPointers() HiddenPointers {
	return HiddenPointers{
		&hidden{number: 3, text: "pointer", items: []int{3}, attrs: map[string]int{"pointer": 3}},
		nil,
	}
}

func HiddenPointersAreZero(values HiddenPointers) bool {
	for _, value := range values {
		if value != nil && !hiddenIsZero(*value) {
			return false
		}
	}
	return true
}

func hiddenIsZero(value hidden) bool {
	return value.number == 0 && value.text == "" && value.items == nil && value.attrs == nil
}
