package embed

import (
	"encoding/json"
	"math"
	"math/rand"
	"testing"
)

// synthetic makes unit vectors. Positives lean towards one direction, like
// meeting messages lean towards "meeting" meaning in the real model.
func synthetic(n, d int, posShare float64, seed int64) ([][]float32, []bool) {
	r := rand.New(rand.NewSource(seed))
	x := make([][]float32, n)
	y := make([]bool, n)
	for i := range x {
		v := make([]float64, d)
		for j := range v {
			v[j] = r.NormFloat64()
		}
		y[i] = r.Float64() < posShare
		if y[i] {
			v[0] += 2.5
			v[1] -= 1.5
		}
		var norm float64
		for _, f := range v {
			norm += f * f
		}
		norm = math.Sqrt(norm)
		x[i] = make([]float32, d)
		for j, f := range v {
			x[i][j] = float32(f / norm)
		}
	}
	return x, y
}

func TestTrainSeparatesSyntheticData(t *testing.T) {
	x, y := synthetic(4000, 16, 0.05, 1)
	c, err := Train(x, y, TrainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c.AUCTrain < 0.9 {
		t.Fatalf("train AUC = %.3f, want >= 0.9", c.AUCTrain)
	}

	// New data from the same source: the model must still rank well.
	tx, ty := synthetic(4000, 16, 0.05, 2)
	scores := make([]float64, len(tx))
	flagged, caught, pos := 0, 0, 0
	for i, v := range tx {
		scores[i] = c.Score(v)
		if c.Flags(v) {
			flagged++
			if ty[i] {
				caught++
			}
		}
		if ty[i] {
			pos++
		}
	}
	if auc := AUC(scores, ty); auc < 0.9 {
		t.Fatalf("test AUC = %.3f, want >= 0.9", auc)
	}
	share := float64(flagged) / float64(len(tx))
	if share < 0.07 || share > 0.13 {
		t.Fatalf("flagged share = %.3f, want about 0.10", share)
	}
	if float64(caught)/float64(pos) < 0.7 {
		t.Fatalf("caught %d of %d positives in the top 10%%", caught, pos)
	}

	// It survives a JSON round trip, which is how it is saved.
	b, _ := json.Marshal(c)
	var back Classifier
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Score(tx[0]) != c.Score(tx[0]) {
		t.Fatal("score changed after JSON round trip")
	}
}

func TestTrainRefusesOneClass(t *testing.T) {
	x := [][]float32{{1, 0}, {0, 1}}
	if _, err := Train(x, []bool{false, false}, TrainOptions{}); err == nil {
		t.Fatal("want an error with no positives")
	}
	if _, err := Train(nil, nil, TrainOptions{}); err == nil {
		t.Fatal("want an error with no data")
	}
}

func TestAUC(t *testing.T) {
	if got := AUC([]float64{0.1, 0.2, 0.8, 0.9}, []bool{false, false, true, true}); got != 1 {
		t.Fatalf("perfect AUC = %v", got)
	}
	if got := AUC([]float64{0.5, 0.5}, []bool{false, true}); got != 0.5 {
		t.Fatalf("tied AUC = %v", got)
	}
}

func TestTopShareThreshold(t *testing.T) {
	s := make([]float64, 100)
	for i := range s {
		s[i] = float64(i)
	}
	th := TopShareThreshold(s, 0.10)
	n := 0
	for _, v := range s {
		if v >= th {
			n++
		}
	}
	if n != 10 {
		t.Fatalf("%d scores at or above the threshold, want 10", n)
	}
}

func TestVecRoundTrip(t *testing.T) {
	v := []float32{0.5, -1.25, 3e-7}
	got := DecodeVec(EncodeVec(v))
	for i := range v {
		if got[i] != v[i] {
			t.Fatalf("got %v, want %v", got, v)
		}
	}
	if DecodeVec([]byte{1, 2, 3}) != nil {
		t.Fatal("bad length should give nil")
	}
}

func TestNilClassifierIsSafe(t *testing.T) {
	var c *Classifier
	if c.Flags([]float32{1}) || c.Score([]float32{1}) != 0 {
		t.Fatal("nil classifier must never flag")
	}
}

func TestTrainSkipsBadVectors(t *testing.T) {
	x, y := synthetic(1000, 8, 0.1, 3)
	x = append(x, []float32{1, 2}, []float32{float32(math.NaN()), 0, 0, 0, 0, 0, 0, 0})
	y = append(y, true, false)
	c, err := Train(x, y, TrainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Skipped != 2 || len(c.Weights) != 8 {
		t.Fatalf("skipped %d, dim %d; want 2, 8", c.Skipped, len(c.Weights))
	}
}
