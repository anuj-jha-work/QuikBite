package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

type dish struct {
	ID, Name, Description, Label, Photo string
	Price                               int
}

var menu = []dish{
	{"paneer", "Tandoori Paneer Bowl", "Jeera rice, smoky paneer, kachumber and pudina chutney.", "House Favourite", "paneer", 249},
	{"biryani", "Hyderabadi Veg Dum Biryani", "Slow-cooked basmati, fragrant masala and cooling raita.", "Dum Special", "biryani", 279},
	{"chole", "Amritsari Chole Kulcha", "Spiced chickpeas, buttered kulcha and pickled onions.", "Punjabi Classic", "chole", 189},
	{"roll", "Paneer Kathi Roll", "Charred paneer, tangy onions and mint chutney in a flaky paratha.", "Street Favourite", "roll", 169},
}

type cartItem struct {
	ID       string `json:"id"`
	Quantity int    `json:"quantity"`
	Spice    string `json:"spice"`
}
type cart struct {
	Quantity, Total int
	Key, Summary    string
	DishQuantities  map[string]int
}

func makeCart(raw string, legacyQty int) (cart, bool) {
	var items []cartItem
	if raw == "" {
		items = []cartItem{{"paneer", legacyQty, "medium"}}
	} else if len(raw) > 2048 || json.Unmarshal([]byte(raw), &items) != nil {
		return cart{}, false
	}
	if len(items) == 0 || len(items) > 12 {
		return cart{}, false
	}
	counts := map[string]int{}
	for _, i := range items {
		if i.Quantity < 1 || i.Quantity > 10 || (i.Spice != "mild" && i.Spice != "medium" && i.Spice != "hot") {
			return cart{}, false
		}
		found := false
		for _, d := range menu {
			if d.ID == i.ID {
				found = true
				break
			}
		}
		if !found {
			return cart{}, false
		}
		counts[i.ID+":"+i.Spice] += i.Quantity
	}
	c := cart{DishQuantities: make(map[string]int)}
	var keys, labels []string
	for _, d := range menu {
		for _, spice := range []string{"mild", "medium", "hot"} {
			q := counts[d.ID+":"+spice]
			if q == 0 {
				continue
			}
			c.Quantity += q
			c.DishQuantities[d.ID] += q
			c.Total += q * d.Price
			keys = append(keys, fmt.Sprintf("%s:%s:%d", d.ID, spice, q))
			labels = append(labels, fmt.Sprintf("%d× %s (%s)", q, d.Name, spice))
		}
	}
	if c.Quantity < 1 || c.Quantity > 10 {
		return cart{}, false
	}
	c.Key = strings.Join(keys, "|")
	c.Summary = strings.Join(labels, " · ")
	return c, true
}
