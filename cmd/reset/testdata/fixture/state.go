package fixture

import (
	"time"

	"resetfixture/child"
)

type Count int
type Names []string
type Counts map[string]int

type RecursivePointer *RecursivePointer
type MutualPointer *OtherPointer
type OtherPointer *MutualPointer
type RecursiveArray [1]*RecursiveArray
type PointerArray *[1]PointerArray

type Plain struct {
	Value int
	Names []string
}

// generate:reset
type State struct {
	number       int
	text         string
	active       bool
	complexValue complex128
	named        Count
	values       Names
	entries      Counts
	nilSlice     []int
	nilMap       map[string]int
	textP        *string
	numberP      *int
	numberPP     **int
	sliceP       *[]int
	mapP         *map[string]int
	arrayP       *[2]int
	nilP         *int
	Child        child.Child
	ChildP       *child.Child
	Custom       child.Custom
	CustomP      *child.Custom
	Empty        Plain
	Foreign      time.Time
	Opaque       child.HiddenValues
	OpaqueAlias  child.HiddenValuesAlias
	OpaqueP      child.HiddenPointers
	Fixed        [2]*int
	Function     func()
	Channel      chan int
	Interface    any
	Next         *State
	pointerCycle RecursivePointer
	mutualCycle  OtherPointer
	arrayCycle   RecursiveArray
	pointerArray PointerArray
	_            uint64
}

// generate:reset
type (
	First  struct{ Value int }
	Second struct{ Values []int }
)

type (
	// generate:reset
	Third     struct{ Value string }
	Untouched struct{ Reset int }
)

// generate:reset
type Box[T any] struct{ Value T }
