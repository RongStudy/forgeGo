package collection_test

import (
	"fmt"
	"strconv"

	"github.com/RongStudy/forgeGo/toolkit/collection"
)

func ExampleMap() {
	fmt.Println(collection.Map([]int{2, 4, 6}, func(n int) int { return n * 10 }))
	// Output: [20 40 60]
}

func ExampleMapErr() {
	values, err := collection.MapErr([]string{"12", "bad", "34"}, strconv.Atoi)
	fmt.Println(values == nil, err)
	// Output: true collection.MapErr: index 1: strconv.Atoi: parsing "bad": invalid syntax
}

func ExampleFilter() {
	fmt.Println(collection.Filter([]int{4, 1, 2, 3}, func(n int) bool { return n%2 == 0 }))
	// Output: [4 2]
}

func ExampleFilterMap() {
	fmt.Println(collection.FilterMap([]int{3, 0, 2}, func(n int) (int, bool) { return n * 10, n%2 == 0 }))
	// Output: [0 20]
}

func ExampleGroupBy() {
	groups := collection.GroupBy([]string{"ant", "bee", "ape"}, func(word string) byte { return word[0] })
	fmt.Println(groups['a'])
	// Output: [ant ape]
}

func ExampleToMap() {
	prices := collection.ToMap([]string{"a10", "b20", "a00"}, func(item string) (byte, string) {
		return item[0], item[1:]
	})
	fmt.Println(prices['a'], prices['b'])
	// Output: 00 20
}

func ExampleUnique() {
	fmt.Println(collection.Unique([]int{3, 1, 3, 2, 1}))
	// Output: [3 1 2]
}

func ExampleUniqueBy() {
	fmt.Println(collection.UniqueBy([]string{"ant", "bee", "ape"}, func(word string) byte { return word[0] }))
	// Output: [ant bee]
}
