package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-16"
)

func mustPlace(t *testing.T, book *impl.OrderBook, order impl.Order) impl.OrderID {
	t.Helper()
	id, err := book.Place(order)
	if err != nil {
		t.Fatalf("place %+v: %v", order, err)
	}
	if id == "" {
		t.Fatalf("place %+v returned an empty order id", order)
	}
	return id
}

func buyOrder(player string, price, qty, at int64) impl.Order {
	return impl.Order{
		Player:   impl.PlayerID(player),
		Side:     impl.SideBuy,
		Price:    price,
		Qty:      qty,
		PlacedAt: impl.UnixMilli(at),
	}
}

func sellOrder(player string, price, qty, at int64) impl.Order {
	return impl.Order{
		Player:   impl.PlayerID(player),
		Side:     impl.SideSell,
		Price:    price,
		Qty:      qty,
		PlacedAt: impl.UnixMilli(at),
	}
}

func TestPlaceReturnsOrderIDAndTracksRemaining(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	id := mustPlace(t, book, buyOrder("p1", 100, 7, 1000))
	remaining, ok := book.Remaining(id)
	if !ok || remaining != 7 {
		t.Fatalf("remaining = %d ok = %v, want 7 true", remaining, ok)
	}
	open := book.OpenOrders("p1")
	if len(open) != 1 || open[0] != id {
		t.Fatalf("open orders = %v, want [%s]", open, id)
	}
}

func TestPlaceRejectsInvalidSide(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	_, err := book.Place(impl.Order{
		Player:   "p1",
		Side:     impl.Side("borrow"),
		Price:    100,
		Qty:      1,
		PlacedAt: 1000,
	})
	if !errors.Is(err, impl.ErrInvalidSide) {
		t.Fatalf("err = %v, want ErrInvalidSide", err)
	}
	if got := book.OpenOrders("p1"); len(got) != 0 {
		t.Fatalf("open orders = %v, want empty", got)
	}
}

func TestBestReportsHighestBidAndLowestAsk(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	mustPlace(t, book, buyOrder("p2", 102, 3, 2000))
	mustPlace(t, book, sellOrder("p3", 105, 4, 3000))
	mustPlace(t, book, sellOrder("p4", 103, 2, 4000))
	bid, ask, ok := book.Best()
	if !ok {
		t.Fatal("best ok = false, want true")
	}
	if bid.Price != 102 || bid.Qty != 3 {
		t.Fatalf("bid = %+v, want price 102 qty 3", bid)
	}
	if ask.Price != 103 || ask.Qty != 2 {
		t.Fatalf("ask = %+v, want price 103 qty 2", ask)
	}
}

func TestBestRequiresBothSides(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	mustPlace(t, book, buyOrder("p2", 101, 2, 2000))
	bid, _, ok := book.Best()
	if ok {
		t.Fatal("best ok = true with an empty ask side")
	}
	if bid.Price != 101 || bid.Qty != 2 {
		t.Fatalf("bid = %+v, want price 101 qty 2", bid)
	}
}

func TestMatchUsesEarlierOrderPrice(t *testing.T) {
	earlyBid := impl.NewOrderBook("sword-of-dawn")
	bidID := mustPlace(t, earlyBid, buyOrder("p1", 100, 4, 1000))
	askID := mustPlace(t, earlyBid, sellOrder("p2", 98, 4, 2000))
	trades := earlyBid.Match(3000, 8)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	trade := trades[0]
	if trade.ID == "" {
		t.Fatal("empty trade id")
	}
	if trade.Price != 100 || trade.Qty != 4 {
		t.Fatalf("trade = %+v, want price 100 qty 4", trade)
	}
	if trade.BidOrder != bidID || trade.AskOrder != askID {
		t.Fatalf("trade orders = %s/%s, want %s/%s", trade.BidOrder, trade.AskOrder, bidID, askID)
	}
	if trade.BidPlayer != "p1" || trade.AskPlayer != "p2" {
		t.Fatalf("trade players = %s/%s, want p1/p2", trade.BidPlayer, trade.AskPlayer)
	}

	earlyAsk := impl.NewOrderBook("sword-of-dawn")
	mustPlace(t, earlyAsk, sellOrder("p3", 105, 6, 1000))
	mustPlace(t, earlyAsk, buyOrder("p4", 110, 6, 2000))
	trades = earlyAsk.Match(3000, 8)
	if len(trades) != 1 || trades[0].Price != 105 {
		t.Fatalf("trades = %+v, want one trade at price 105", trades)
	}
}

func TestMatchHonoursPricePriority(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	lowBid := mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	highBid := mustPlace(t, book, buyOrder("p2", 102, 5, 2000))
	mustPlace(t, book, sellOrder("p3", 101, 5, 3000))
	trades := book.Match(4000, 8)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	if trades[0].BidOrder != highBid {
		t.Fatalf("matched bid = %s, want %s", trades[0].BidOrder, highBid)
	}
	if trades[0].Price != 102 {
		t.Fatalf("trade price = %d, want 102", trades[0].Price)
	}
	if _, ok := book.Remaining(highBid); ok {
		t.Fatal("high bid still open after a full fill")
	}
	if remaining, ok := book.Remaining(lowBid); !ok || remaining != 5 {
		t.Fatalf("low bid remaining = %d ok = %v, want 5 true", remaining, ok)
	}
}

func TestMatchHonoursTimePriority(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	first := mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	second := mustPlace(t, book, buyOrder("p2", 100, 5, 2000))
	mustPlace(t, book, sellOrder("p3", 100, 5, 3000))
	trades := book.Match(4000, 8)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	if trades[0].BidOrder != first {
		t.Fatalf("matched bid = %s, want earlier %s", trades[0].BidOrder, first)
	}
	if remaining, ok := book.Remaining(second); !ok || remaining != 5 {
		t.Fatalf("later bid remaining = %d ok = %v, want 5 true", remaining, ok)
	}
}

func TestPartialFillLeavesRemainderOpen(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	bid := mustPlace(t, book, buyOrder("p1", 100, 10, 1000))
	mustPlace(t, book, sellOrder("p2", 100, 4, 2000))
	trades := book.Match(3000, 8)
	if len(trades) != 1 || trades[0].Qty != 4 {
		t.Fatalf("trades = %+v, want one trade of qty 4", trades)
	}
	if remaining, ok := book.Remaining(bid); !ok || remaining != 6 {
		t.Fatalf("remaining = %d ok = %v, want 6 true", remaining, ok)
	}
	mustPlace(t, book, sellOrder("p3", 100, 6, 4000))
	trades = book.Match(5000, 8)
	if len(trades) != 1 || trades[0].BidOrder != bid || trades[0].Qty != 6 {
		t.Fatalf("trades = %+v, want one trade of qty 6 on %s", trades, bid)
	}
	if remaining, ok := book.Remaining(bid); ok || remaining != 0 {
		t.Fatalf("remaining = %d ok = %v, want 0 false", remaining, ok)
	}
}

func TestCancelReleasesRemainderAfterPartialFill(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	bid := mustPlace(t, book, buyOrder("p1", 100, 10, 1000))
	mustPlace(t, book, sellOrder("p2", 100, 4, 2000))
	trades := book.Match(3000, 8)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	if err := book.Cancel(bid, "p1"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if remaining, ok := book.Remaining(bid); ok || remaining != 0 {
		t.Fatalf("remaining = %d ok = %v, want 0 false", remaining, ok)
	}
	if open := book.OpenOrders("p1"); len(open) != 0 {
		t.Fatalf("open orders = %v, want empty", open)
	}
	if pending := book.Pending(); pending != 1 {
		t.Fatalf("pending = %d, want 1", pending)
	}
	if extra := book.Match(4000, 8); len(extra) != 0 {
		t.Fatalf("extra trades = %+v, want none", extra)
	}
}

func TestCancelErrorsForForeignPlayerAndUnknownOrder(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	bid := mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	if err := book.Cancel(bid, "p2"); !errors.Is(err, impl.ErrNotOrderOwner) {
		t.Fatalf("err = %v, want ErrNotOrderOwner", err)
	}
	if err := book.Cancel(impl.OrderID("order-ghost"), "p1"); !errors.Is(err, impl.ErrOrderNotFound) {
		t.Fatalf("err = %v, want ErrOrderNotFound", err)
	}
	if remaining, ok := book.Remaining(bid); !ok || remaining != 5 {
		t.Fatalf("remaining = %d ok = %v, want 5 true", remaining, ok)
	}
}

func TestSettleIsIdempotent(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	mustPlace(t, book, sellOrder("p2", 100, 5, 2000))
	trades := book.Match(3000, 8)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	id := trades[0].ID
	if err := book.Settle(id); err != nil {
		t.Fatalf("first settle: %v", err)
	}
	if err := book.Settle(id); err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if settled := book.Settled(); settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
	if pending := book.Pending(); pending != 0 {
		t.Fatalf("pending = %d, want 0", pending)
	}
}

func TestSettleRejectsUnknownTrade(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	if err := book.Settle(impl.TradeID("trade-ghost")); !errors.Is(err, impl.ErrUnknownTrade) {
		t.Fatalf("err = %v, want ErrUnknownTrade", err)
	}
}

func TestMatchRespectsTradeBudget(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	bidOne := mustPlace(t, book, buyOrder("p1", 100, 5, 1000))
	bidTwo := mustPlace(t, book, buyOrder("p2", 100, 5, 2000))
	askOne := mustPlace(t, book, sellOrder("p3", 100, 5, 3000))
	askTwo := mustPlace(t, book, sellOrder("p4", 100, 5, 4000))
	trades := book.Match(5000, 1)
	if len(trades) != 1 {
		t.Fatalf("trades = %d, want 1", len(trades))
	}
	if trades[0].BidOrder != bidOne || trades[0].AskOrder != askOne {
		t.Fatalf("trade = %+v, want %s/%s", trades[0], bidOne, askOne)
	}
	if pending := book.Pending(); pending != 1 {
		t.Fatalf("pending = %d, want 1", pending)
	}
	rest := book.Match(6000, 8)
	if len(rest) != 1 {
		t.Fatalf("rest trades = %d, want 1", len(rest))
	}
	if rest[0].BidOrder != bidTwo || rest[0].AskOrder != askTwo {
		t.Fatalf("rest trade = %+v, want %s/%s", rest[0], bidTwo, askTwo)
	}
}

func TestPlayerOpenLimitRejectsNinthOrder(t *testing.T) {
	book := impl.NewOrderBook("sword-of-dawn")
	for i := 0; i < impl.MaxOpenOrdersPerPlayer; i++ {
		mustPlace(t, book, buyOrder("p-heavy", int64(100+i), 1, int64(1000+i)))
	}
	_, err := book.Place(buyOrder("p-heavy", 200, 1, 9000))
	if !errors.Is(err, impl.ErrPlayerLimit) {
		t.Fatalf("err = %v, want ErrPlayerLimit", err)
	}
	if open := book.OpenOrders("p-heavy"); len(open) != impl.MaxOpenOrdersPerPlayer {
		t.Fatalf("open orders = %d, want %d", len(open), impl.MaxOpenOrdersPerPlayer)
	}
	mustPlace(t, book, buyOrder("p-light", 200, 1, 9100))
}

func TestConcurrentPlaceKeepsBookConsistent(t *testing.T) {
	book := impl.NewOrderBook("arena-token")
	const workers = 16
	ids := make([]impl.OrderID, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			ids[slot], errs[slot] = book.Place(buyOrder("p"+strconv.Itoa(slot), 100, 1, int64(1000+slot)))
		}(i)
	}
	wg.Wait()
	seen := make(map[impl.OrderID]bool, workers)
	for slot, err := range errs {
		if err != nil {
			t.Fatalf("place %d: %v", slot, err)
		}
	}
	for _, id := range ids {
		if id == "" {
			t.Fatal("empty order id")
		}
		if seen[id] {
			t.Fatalf("duplicate order id %s", id)
		}
		seen[id] = true
	}
	bid, _, ok := book.Best()
	if ok {
		t.Fatal("best ok = true without sell orders")
	}
	if bid.Price != 100 || bid.Qty != workers || bid.Orders != workers {
		t.Fatalf("bid = %+v, want price 100 qty %d orders %d", bid, workers, workers)
	}
}
