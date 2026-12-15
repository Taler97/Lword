package password

import "testing"

func TestHashAndVerify(t *testing.T) {
	h, err := Hash("secret123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	ok, needs := Verify(h, "secret123")
	if !ok || needs {
		t.Fatalf("Verify ok=%v needs=%v", ok, needs)
	}
	if ok, _ := Verify(h, "secret124"); ok {
		t.Fatal("wrong password accepted")
	}
	h2, err := Hash("secret123")
	if err != nil {
		t.Fatalf("Hash2: %v", err)
	}
	if h == h2 {
		t.Fatal("salt is not random")
	}
}

func TestVerifyRejectsGarbage(t *testing.T) {
	for _, s := range []string{"", "not-a-hash", "bcrypt$1$2$3$4$5", "scrypt$1$2$3$4$5"} {
		if ok, _ := Verify(s, "x"); ok {
			t.Fatalf("garbage accepted: %q", s)
		}
	}
}

// 该向量由现有 Python user-service 的 hashlib.scrypt 生成（URL-safe base64 无 padding）。
func TestPythonScryptCompatibility(t *testing.T) {
	const pythonHash = "scrypt$16384$8$1$MDEyMzQ1Njc4OWFiY2RlZg$dhDZLujkHYPWWPkqxem3GSqxovozcdlk2HBRAAnXPY0"
	ok, needs := Verify(pythonHash, "secret123")
	if !ok || needs {
		t.Fatalf("Python hash verify ok=%v needs=%v", ok, needs)
	}
	if ok, _ := Verify(pythonHash, "wrong"); ok {
		t.Fatal("wrong password accepted")
	}
}

func TestValidate(t *testing.T) {
	if err := Validate("12345678"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	for _, pw := range []string{"short", "1234567", "        ", "七个字符七个字"} {
		if err := Validate(pw); err == nil {
			t.Fatalf("weak password accepted: %q", pw)
		}
	}
}
