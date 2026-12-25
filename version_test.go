package main

import "testing"

func TestCompareAppVersions(t *testing.T) {
 tests:=[]struct{left,right string;want int}{
  {"v1.2.0","1.1.9",1},
  {"1.2.0","v1.2.0",0},
  {"1.2.0","1.2.0-dev",1},
  {"1.2.0-dev","1.2.0",-1},
  {"1.2.1","1.2.0",-0+1},
  {"1.0.0-beta","1.0.0-alpha",1},
  {"0.9.9","1.0.0",-1},
 }
 for _,tt:=range tests{if got:=compareAppVersions(tt.left,tt.right);got!=tt.want{t.Errorf("compareAppVersions(%q,%q)=%d, want %d",tt.left,tt.right,got,tt.want)}}
}
