package kugou

import "testing"

// 付费/会员标记：0 免费，1 会员曲，4 付费专辑。
func TestFeeOf(t *testing.T) {
	cases := []struct {
		pay, priv, price, want int
	}{
		{0, 0, 0, feeFree},    // 普通免费曲
		{0, 10, 0, feeFree},   // 免费曲也常带 privilege=10，不能算 VIP
		{1, 8, 0, feeVip},     // 会员专享
		{2, 0, 0, feeVip},
		{3, 8, 0, feePaid},      // 付费数字专辑
		{0, 0, 2000, feePaid},   // 有价格
		{3, 0, 2000, feePaid},
	}
	for _, c := range cases {
		if got := feeOf(c.pay, c.priv, c.price); got != c.want {
			t.Fatalf("feeOf(%d,%d,%d) = %d, want %d", c.pay, c.priv, c.price, got, c.want)
		}
	}
}

// mobilecdn 的 pay_type 只标到 VIP（会员/付费资源混在一起）。
func TestFeeOfMobile(t *testing.T) {
	cases := map[int]int{0: feeFree, 1: feeVip, 2: feeVip, 3: feeVip}
	for in, want := range cases {
		if got := feeOfMobile(in); got != want {
			t.Fatalf("feeOfMobile(%d) = %d, want %d", in, got, want)
		}
	}
}
