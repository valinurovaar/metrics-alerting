package fixture

import (
	"testing"
	"time"

	"resetfixture/child"
)

// generate:reset
type testOnly struct{ value int }

func TestGeneratedReset(t *testing.T) {
	text, number := "hello", 42
	numberP := &number
	values := []int{1, 2, 3}
	entries := map[string]int{"entry": 1}
	array := [2]int{1, 2}
	first, second := 7, 8
	names := make(Names, 2, 8)
	names[0], names[1] = "one", "two"
	counts := Counts{"count": 1}
	childP := &child.Child{Value: 3, Values: []int{1, 2}}
	customP := &child.Custom{Value: 4}
	next := &State{text: "nested"}
	// These legal recursive types have finite nil-terminated values. There is
	// no primitive or collection leaf to clear, and every pointer must remain.
	var pointerEnd RecursivePointer
	pointerMiddle := RecursivePointer(&pointerEnd)
	pointerHead := RecursivePointer(&pointerMiddle)
	var mutualEnd OtherPointer
	mutualMiddle := MutualPointer(&mutualEnd)
	mutualHead := OtherPointer(&mutualMiddle)
	var arrayEnd RecursiveArray
	arrayHead := RecursiveArray{&arrayEnd}
	var pointerArrayEnd [1]PointerArray
	pointerArrayMiddle := PointerArray(&pointerArrayEnd)
	pointerArrayValues := [1]PointerArray{pointerArrayMiddle}
	pointerArrayHead := PointerArray(&pointerArrayValues)
	state := &State{
		number: 8, text: "value", active: true, complexValue: 2 + 3i, named: 9,
		values: names, entries: counts, textP: &text, numberP: numberP,
		numberPP: &numberP, sliceP: &values, mapP: &entries, arrayP: &array,
		Child: child.Child{Value: 2, Values: []int{3, 4}}, ChildP: childP,
		Custom: child.Custom{Value: 3}, CustomP: customP,
		Empty: Plain{Value: 1, Names: []string{"cleared"}}, Foreign: time.Now(),
		Fixed: [2]*int{&first, &second}, Function: func() {}, Channel: make(chan int),
		Interface: "cleared", Next: next, pointerCycle: pointerHead,
		mutualCycle: mutualHead, arrayCycle: arrayHead, pointerArray: pointerArrayHead,
	}
	namesStorage := &state.values[0]
	childStorage := &state.Child.Values[0]
	childPointerStorage := &childP.Values[0]

	state.Reset()
	if state.number != 0 || state.text != "" || state.active || state.complexValue != 0 || state.named != 0 {
		t.Errorf("primitive fields were not reset: %+v", state)
	}
	if state.values == nil || len(state.values) != 0 || cap(state.values) != 8 || &state.values[:cap(state.values)][0] != namesStorage {
		t.Error("named slice lost its allocation or capacity")
	}
	if state.entries == nil || len(state.entries) != 0 || len(counts) != 0 {
		t.Error("named map was not cleared in place")
	}
	counts["shared"] = 2
	if state.entries["shared"] != 2 {
		t.Error("named map allocation changed")
	}
	if state.nilSlice != nil || state.nilMap != nil || state.nilP != nil {
		t.Error("Reset allocated previously nil fields")
	}
	if state.textP != &text || text != "" || state.numberP != numberP || number != 0 {
		t.Error("primitive pointer values or identities were not reset correctly")
	}
	if state.numberPP != &numberP || *state.numberPP != numberP {
		t.Error("pointer-to-pointer identities changed")
	}
	if state.sliceP != &values || values == nil || len(values) != 0 || cap(values) != 3 {
		t.Error("pointer to slice was not reset in place")
	}
	if state.mapP != &entries || entries == nil || len(entries) != 0 {
		t.Error("pointer to map was not reset in place")
	}
	if state.arrayP != &array || array != [2]int{} {
		t.Error("pointer to array was not reset in place")
	}
	if state.Child.Value != 0 || len(state.Child.Values) != 0 || &state.Child.Values[:cap(state.Child.Values)][0] != childStorage {
		t.Error("value child did not use its generated Reset")
	}
	if state.ChildP != childP || childP.Value != 0 || len(childP.Values) != 0 || &childP.Values[:cap(childP.Values)][0] != childPointerStorage {
		t.Error("pointer child did not use its generated Reset")
	}
	if state.Custom.Value != 0 || state.Custom.ResetCalls != 1 || state.CustomP != customP || customP.Value != 0 || customP.ResetCalls != 1 {
		t.Error("custom child Reset was not called exactly once")
	}
	if state.Empty.Value != 0 || state.Empty.Names != nil || !state.Foreign.IsZero() {
		t.Error("structs without Reset were not zeroed")
	}
	if state.Fixed[0] != &first || state.Fixed[1] != &second || first != 0 || second != 0 {
		t.Error("array elements were not reset in place")
	}
	if state.Function != nil || state.Channel != nil || state.Interface != nil {
		t.Error("reference fields without reset rules were not zeroed")
	}
	if state.Next != next || next.text != "" {
		t.Error("self-referential child was not reset in place")
	}
	if state.pointerCycle != pointerHead || *state.pointerCycle != pointerMiddle || **state.pointerCycle != nil {
		t.Error("recursive pointer type lost its finite pointer chain")
	}
	if state.mutualCycle != mutualHead || *state.mutualCycle != mutualMiddle || **state.mutualCycle != nil {
		t.Error("mutually recursive pointer types lost their finite pointer chain")
	}
	if state.arrayCycle[0] != &arrayEnd || arrayEnd[0] != nil {
		t.Error("recursive array type lost its pointer or terminal nil")
	}
	if state.pointerArray != pointerArrayHead || (*state.pointerArray)[0] != pointerArrayMiddle || pointerArrayEnd[0] != nil {
		t.Error("pointer/array recursive type lost its pointer chain")
	}
	var nilState *State
	nilState.Reset()
	state.Reset()
	if len(state.entries) != 0 || state.Custom.ResetCalls != 2 {
		t.Error("a repeated Reset did not apply the same rules")
	}
}

func TestGroupedAndGenericDeclarations(t *testing.T) {
	first := First{Value: 1}
	second := Second{Values: make([]int, 2, 4)}
	third := Third{Value: "hello"}
	box := Box[int]{Value: 42}
	first.Reset()
	second.Reset()
	third.Reset()
	box.Reset()
	if first.Value != 0 || len(second.Values) != 0 || cap(second.Values) != 4 || third.Value != "" || box.Value != 0 {
		t.Error("grouped or generic declarations were not reset")
	}
	if _, ok := any(&testOnly{}).(interface{ Reset() }); ok {
		t.Error("generator emitted a method for a declaration in a test file")
	}
}

func TestForeignUnexportedElements(t *testing.T) {
	state := &State{
		Opaque:      child.NewHiddenValues(),
		OpaqueAlias: child.NewHiddenValues(),
		OpaqueP:     child.NewHiddenPointers(),
	}
	if child.HiddenValuesAreZero(state.Opaque) || child.HiddenValuesAreZero(state.OpaqueAlias) || child.HiddenPointersAreZero(state.OpaqueP) {
		t.Fatal("foreign fixtures must contain nonzero hidden fields before Reset")
	}
	pointer := state.OpaqueP[0]
	if pointer == nil || state.OpaqueP[1] != nil {
		t.Fatal("foreign pointer fixture must contain one non-nil and one nil element")
	}

	state.Reset()
	if !child.HiddenValuesAreZero(state.Opaque) || !child.HiddenValuesAreZero(state.OpaqueAlias) {
		t.Error("foreign unexported array elements were not reset to their zero values")
	}
	if !child.HiddenPointersAreZero(state.OpaqueP) || state.OpaqueP[0] != pointer || state.OpaqueP[1] != nil {
		t.Error("foreign unexported pointer elements were not reset in place")
	}
}

func TestGenericValuesFollowResetRules(t *testing.T) {
	number := 42
	pointer := Box[*int]{Value: &number}
	pointer.Reset()
	if pointer.Value != &number || number != 0 {
		t.Error("generic pointer lost its identity or did not reset the pointed value")
	}

	slice := Box[[]int]{Value: make([]int, 2, 8)}
	slice.Value[0] = 7
	storage := &slice.Value[0]
	slice.Reset()
	if slice.Value == nil || len(slice.Value) != 0 || cap(slice.Value) != 8 || &slice.Value[:cap(slice.Value)][0] != storage {
		t.Error("generic slice lost its allocation or capacity")
	}

	entries := map[string]int{"entry": 1}
	lookup := Box[map[string]int]{Value: entries}
	lookup.Reset()
	if lookup.Value == nil || len(lookup.Value) != 0 || len(entries) != 0 {
		t.Error("generic map was not cleared in place")
	}
	entries["shared"] = 2
	if lookup.Value["shared"] != 2 {
		t.Error("generic map allocation changed")
	}

	structure := Box[child.Custom]{Value: child.Custom{Value: 3}}
	structure.Reset()
	if structure.Value.Value != 0 || structure.Value.ResetCalls != 1 {
		t.Error("generic struct did not invoke its pointer-receiver Reset")
	}
	childPointer := &child.Custom{Value: 4}
	structurePointer := Box[*child.Custom]{Value: childPointer}
	structurePointer.Reset()
	if structurePointer.Value != childPointer || childPointer.Value != 0 || childPointer.ResetCalls != 1 {
		t.Error("generic pointer to struct did not invoke Reset in place")
	}

	nilPointer := Box[*child.Custom]{}
	nilSlice := Box[[]int]{}
	nilMap := Box[map[string]int]{}
	// Custom.Reset deliberately dereferences its receiver. A nil pointer must
	// stay nil without dispatching to that method.
	nilPointer.Reset()
	nilSlice.Reset()
	nilMap.Reset()
	if nilPointer.Value != nil || nilSlice.Value != nil || nilMap.Value != nil {
		t.Error("generic Reset allocated a previously nil pointer or collection")
	}
}
