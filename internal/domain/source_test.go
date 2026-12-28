package domain

import (
	"errors"
	"testing"
)

func TestListingRef(t *testing.T) {
	r, err := ParseListingRef(" zonaprop/48845214 ")
	if err != nil || r != (ListingRef{Source: "zonaprop", ID: "48845214"}) || r.String() != "zonaprop/48845214" {
		t.Fatalf("%+v %v", r, err)
	}
	for _, bad := range []string{"", "48845214", "zonaprop/", "/1", "F1/1", "zonaprop/a/b", "1f/2"} {
		if _, err := ParseListingRef(bad); !errors.Is(err, ErrInvalidRef) {
			t.Errorf("%q: esperaba ErrInvalidRef, got %v", bad, err)
		}
	}
	if !(ListingRef{}).IsZero() || (Listing{Source: "misitio", ID: "9"}).Ref().String() != "misitio/9" {
		t.Error("Ref/IsZero")
	}
	if SourceID("zonaprop").Valid() != true || SourceID("").Valid() || SourceID("f-1").Valid() {
		t.Error("SourceID.Valid")
	}
}
