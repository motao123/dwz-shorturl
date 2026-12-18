package service

import (
	"encoding/json"
	"testing"
)

// P3-4：真实后端 E2E 抓到的缺陷 —— 会员数据中心（/member/api/overview）在
// 没有任何点击数据时，Trend/Top/ReferrerTypes/Devices/Browsers/Countries
// 是 nil 切片，序列化成 JSON 的 `null`；会员端模板里
// `v-for="p in overview.trend"` 与 `overview.top.length` 直接 TypeError，
// 整个数据中心页面白屏。契约上这些字段是数组，为空必须是 []。
//
// 用 JSON 序列化断言而不是比较切片：要锁的是「对外 JSON 里的形状」。
func TestMemberOverviewEmptyFieldsAreArraysNotNull(t *testing.T) {
	res := &MemberOverview{
		Days:          7,
		Trend:         []MemberTrendPoint{},
		Top:           []MemberTopLink{},
		ReferrerTypes: []MemberDevice{},
		Devices:       []MemberDevice{},
		Browsers:      []MemberDevice{},
		Countries:     []MemberDevice{},
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"trend", "top", "referrer_types", "devices", "browsers", "countries"} {
		if string(decoded[field]) == "null" {
			t.Errorf("%s 序列化成了 null：前端对它取 length / 遍历会直接崩（P3-4）", field)
		}
	}
}

// 同时锁住 Overview 的构造点：新建结果时就必须把切片初始化成空切片，
// 只在某一条 return 路径上补 [] 是修不干净的（db == nil 那条会漏）。
func TestMemberOverviewInitialisesSlicesInConstructor(t *testing.T) {
	svc := &memberApiService{}
	res, err := svc.Overview(7, 7)
	if err != nil {
		t.Fatal(err)
	}
	if res.Trend == nil || res.Top == nil || res.ReferrerTypes == nil ||
		res.Devices == nil || res.Browsers == nil || res.Countries == nil {
		t.Fatal("Overview 返回的切片是 nil（会被序列化成 null）；构造时就要初始化成空切片")
	}
}
