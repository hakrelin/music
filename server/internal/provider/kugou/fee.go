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

// feeOf 按酷狗字段推断标记。payType 3 表示数字专辑；privilege>0 表示有会员/付费限制；
// price>0 表示这张专辑要单独买。
func feeOf(payType, privilege, price int) int {
	switch {
	case payType == 3 || price > 0:
		return feePaid
	case privilege > 0 || payType == 1 || payType == 2:
		return feeVip
	default:
		return feeFree
	}
}
