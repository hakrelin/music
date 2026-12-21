package kugou

import (
	"reflect"
	"testing"
	"time"
)

func TestMemberships(t *testing.T) {
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		data string
		want []Membership
	}{
		{"独立音乐包", `{"userid":42,"is_vip":0,"m_type":1,"vip_end_time":"2020-01-01 00:00:00","m_end_time":"2030-06-30 12:30:00","busi_vip":[null,{"is_vip":0}]}`, []Membership{{"音乐包", "2030-06-30 12:30:00"}}},
		{"到期边界按北京时间", `{"userid":"42","is_vip":"0","m_type":"1","m_end_time":"2026-12-21 12:00:00"}`, []Membership{}},
		{"普通账号", `{"userid":42,"is_vip":0,"m_type":0}`, []Membership{}},
		{"会员", `{"userid":42,"is_vip":1,"vip_type":1,"m_type":0}`, []Membership{{"酷狗 VIP", ""}}},
		{"超级会员与音乐包", `{"userid":42,"is_vip":1,"vip_type":6,"m_type":1}`, []Membership{{"超级 VIP", ""}, {"音乐包", ""}}},
		{"概念版套餐", `{"userid":42,"is_vip":0,"m_type":0,"busi_vip":[{"userid":42,"is_vip":1,"product_type":"svip"}]}`, []Membership{{"概念版 VIP", ""}}},
		{"账号不符", `{"userid":7,"is_vip":1,"m_type":1}`, nil},
		{"缺少字段", `{"userid":42}`, nil},
		{"未知套餐", `{"userid":42,"is_vip":0,"m_type":0,"busi_vip":[{"userid":42,"is_vip":1,"product_type":"unknown"}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseMemberships([]byte(`{"status":1,"data":`+tc.data+`}`), "42", now)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}
