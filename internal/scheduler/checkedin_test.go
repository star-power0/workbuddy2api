// checkedin_test.go CheckedInToday 判定：今天且有成功 → true；昨天 / 全失败 / 旧文件无 date → false。
package scheduler

import (
	"testing"
	"time"
)

func TestCheckedInToday(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	cases := []struct {
		name string
		rep  CheckinReport
		want bool
	}{
		{"今天有成功", CheckinReport{Date: today, Results: []CheckinResult{{OK: false}, {OK: true}}}, true},
		{"今天幂等已签到也算成功", CheckinReport{Date: today, Results: []CheckinResult{{OK: true, Msg: "今天已签到"}}}, true},
		{"今天全失败不算已签", CheckinReport{Date: today, Results: []CheckinResult{{OK: false}}}, false},
		{"昨天成功不算今天已签", CheckinReport{Date: yesterday, Results: []CheckinResult{{OK: true}}}, false},
		{"旧文件无 date 字段", CheckinReport{Results: []CheckinResult{{OK: true}}}, false},
		{"今天无结果", CheckinReport{Date: today}, false},
	}
	for _, c := range cases {
		if got := c.rep.CheckedInToday(); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
