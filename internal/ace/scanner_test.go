package ace
import("context";"encoding/base64";"encoding/binary";"encoding/json";"os";"path/filepath";"testing")
func TestInspectRejectsNonPEFile(t *testing.T){p:=filepath.Join(t.TempDir(),"SGuard64.exe");if e:=os.WriteFile(p,[]byte("not an executable"),0600);e!=nil{t.Fatal(e)};if _,e:=inspect(p);e==nil{t.Fatal("expected a non-PE candidate to be rejected")}}
func TestScanReportsMissingRoot(t *testing.T){r,e:=ScanContext(context.Background(),[]string{filepath.Join(t.TempDir(),"missing")},4,nil);if e!=nil{t.Fatal(e)};if len(r.Instances)!=0||len(r.Issues)!=1{t.Fatalf("expected one issue and no instances, got %#v",r)}}
func TestScanFindsCandidateAndReportsProgress(t *testing.T){root:=t.TempDir();p:=filepath.Join(root,"nested","SGuard64.exe");if e:=os.MkdirAll(filepath.Dir(p),0700);e!=nil{t.Fatal(e)};if e:=os.WriteFile(p,minimalPE(),0600);e!=nil{t.Fatal(e)};called:=false;r,e:=ScanContext(context.Background(),[]string{root},4,func(p ScanProgress){called=called||p.ScannedDirectories>0});if e!=nil{t.Fatal(e)};if len(r.Instances)!=1||r.Instances[0].SHA256==""||!called{t.Fatalf("candidate or progress missing: %#v",r)}}
func TestScanHonorsCancellation(t *testing.T){ctx,cancel:=context.WithCancel(context.Background());cancel();_,e:=ScanContext(ctx,[]string{t.TempDir()},4,nil);if e!=context.Canceled{t.Fatalf("expected cancellation, got %v",e)}}
func minimalPE() []byte {
	data := make([]byte, 128)
	copy(data[:2], "MZ")
	binary.LittleEndian.PutUint32(data[0x3c:0x40], 64)
	copy(data[64:68], []byte{'P', 'E', 0, 0})
	return data
}

func TestClassifySignatureStates(t *testing.T) {
	cases := map[string]SignatureStatus{
		"Valid": SignatureValid,
		"HashMismatch": SignatureInvalid,
		"NotSigned": SignatureUnsigned,
		"NotTrusted": SignatureUnverified,
		"UnknownError": SignatureUnverified,
		"unexpected": SignatureUnverified,
	}
	for input, expected := range cases {
		if got := classifySignature(input); got != expected {
			t.Errorf("classifySignature(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestInspectRejectsInvalidPEHeader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "SGuard64.exe")
	data := minimalPE()
	data[64] = 'X'
	if err := os.WriteFile(p, data, 0600); err != nil { t.Fatal(err) }
	if _, err := inspect(p); err == nil { t.Fatal("expected invalid PE signature to be rejected") }
}

func TestDecodeWindowsEvidencePreservesChineseText(t *testing.T) {
	want := signatureEvidence{
		Version: "1.0.2612.63",
		Status: "Valid",
		Signer: "CN=ACEVILLE PTE LTD",
		Message: "签名通过验证。",
	}
	jsonData, err := json.Marshal(want)
	if err != nil { t.Fatal(err) }
	encoded := []byte(base64.StdEncoding.EncodeToString(jsonData))
	got, err := decodeWindowsEvidence(encoded)
	if err != nil { t.Fatal(err) }
	if got != want { t.Fatalf("decoded evidence = %#v, want %#v", got, want) }
}
