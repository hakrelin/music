package kugou

// 酷狗曲目「付费/会员」标记。
//
// 搜索接口给每首歌两套字段：
//
//	PayType / Privilege / Price       → 128k 档的授权
//	HQPayType / HQPrivilege/ HQPrice   → 320k 档的授权
//	SQPayType / SQPkgPrice             → 无损档
//
// 这里映射成 model.Track.Fee（与网易云一致的语义），供前端显示标记：
//
//	0 = 免费
//	1 = 会员/VIP 曲（登录后可听）
//	4 = 付费专辑（需要购买，登录也没用）
const (
	feeFree  = 0
	feeVip   = 1
	feePaid  = 4
)

// feeOf 按酷狗字段推断标记。
//
// 只信 PayType / Price：酷狗对免费曲目也会给 privilege=10（例如精选集里的东方同人），
// 拿 privilege 判 VIP 会把整张免费歌单标成会员曲，所以这里刻意不用它。
//
//	payType 0 免费；1/2 会员专享；3 数字专辑（要单独买）
//	price > 0 同样按付费专辑处理
func feeOf(payType, _ int, price int) int {
	switch {
	case payType == 3 || price > 0:
		return feePaid
	case payType == 1 || payType == 2:
		return feeVip
	default:
		return feeFree
	}
}

// feeOfMobile 是 mobilecdn 搜索的映射。
//
// mobilecdn 的 pay_type 语义和网页版 PayType 不一样：它对「付费资源」一律给 3
// （会员曲、数字专辑混在一起，没有价格字段可区分）。所以这里只标到「VIP」，
// 精确的「付费专辑」判定交给 song_search_v2（那边有 Price 可参考）。
func feeOfMobile(payType int) int {
	if payType > 0 {
		return feeVip
	}
	return feeFree
}
