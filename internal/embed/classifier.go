package embed

import (
	"errors"
	"math"
	"sort"
)

// Classifier is a logistic regression (a simple linear model that gives a
// score from 0 to 1) over message vectors. A high score means "this message
// looks like meeting talk".
//
// It is plain data, so it can be saved as JSON and loaded again.
type Classifier struct {
	Model     string    `json:"model"` // the embedding model the vectors came from
	Weights   []float64 `json:"weights"`
	Bias      float64   `json:"bias"`
	Threshold float64   `json:"threshold"` // a score >= this counts as a hit
	Positives int       `json:"positives"`
	Negatives int       `json:"negatives"`
	AUCTrain  float64   `json:"auc_train"` // how well it ranks its own training data, 0.5 to 1
	TrainedAt int64     `json:"trained_at"`
	// Skipped counts training vectors left out: wrong length, NaN or Inf.
	Skipped int `json:"skipped"`
	// NegativesTotal is how many negatives there were before sampling.
	// Negatives is the sample the model was trained on.
	NegativesTotal int `json:"negatives_total"`
}

// Score returns the chance (0 to 1) that the vector is meeting talk. It
// returns 0 when the vector does not fit the model.
func (c *Classifier) Score(v []float32) float64 {
	if c == nil || len(v) != len(c.Weights) {
		return 0
	}
	z := c.Bias
	for j, w := range c.Weights {
		z += w * float64(v[j])
	}
	return sigmoid(z)
}

// Flags reports whether the vector scores at or above the threshold.
func (c *Classifier) Flags(v []float32) bool {
	if c == nil || len(v) != len(c.Weights) {
		return false
	}
	return c.Score(v) >= c.Threshold
}

// TrainOptions tune Train. Zero values mean "use the default".
type TrainOptions struct {
	L2           float64 // weight penalty; default 1e-4
	Iterations   int     // default 400
	LearningRate float64 // default 0.05
	// TopShare is the share of training messages that should score at or
	// above the threshold. Default 0.10 (the top 10%).
	TopShare float64
}

func (o TrainOptions) withDefaults() TrainOptions {
	if o.L2 <= 0 {
		o.L2 = 1e-4
	}
	if o.Iterations <= 0 {
		o.Iterations = 400
	}
	if o.LearningRate <= 0 {
		o.LearningRate = 0.05
	}
	if o.TopShare <= 0 || o.TopShare >= 1 {
		o.TopShare = 0.10
	}
	return o
}

// Train fits the classifier. x holds one vector per message, y says which
// ones are meeting messages.
//
// How it works, in short:
//   - Each feature is scaled to mean 0 and spread 1 inside the loop, so plain
//     gradient steps work well. The final weights are for the raw vectors.
//   - Class weights are balanced: the few positives count as much as the
//     many negatives together.
//   - L2 keeps the weights small. Adam (a common step-size rule) does the
//     steps on the full data set.
func Train(x [][]float32, y []bool, opt TrainOptions) (*Classifier, error) {
	opt = opt.withDefaults()
	if len(x) == 0 || len(x) != len(y) {
		return nil, errors.New("embed: no training data")
	}
	// The length most vectors have is the model's length. Vectors of another
	// length, or with NaN or Inf, are skipped and counted.
	lens := map[int]int{}
	for _, v := range x {
		lens[len(v)]++
	}
	d := 0
	for l, c := range lens {
		if l > 0 && (d == 0 || c > lens[d]) {
			d = l
		}
	}
	if d == 0 {
		return nil, errors.New("embed: empty vectors")
	}
	skipped := 0
	cx := make([][]float32, 0, len(x))
	cy := make([]bool, 0, len(y))
	for i, v := range x {
		if len(v) != d || !finite(v) {
			skipped++
			continue
		}
		cx = append(cx, v)
		cy = append(cy, y[i])
	}
	x, y = cx, cy
	n := len(x)
	pos := 0
	for i := range x {
		if y[i] {
			pos++
		}
	}
	neg := n - pos
	if pos == 0 || neg == 0 {
		return nil, errors.New("embed: need both meeting and other messages")
	}

	// Mean and spread of each feature.
	mu := make([]float64, d)
	sd := make([]float64, d)
	for _, v := range x {
		for j, f := range v {
			mu[j] += float64(f)
		}
	}
	for j := range mu {
		mu[j] /= float64(n)
	}
	for _, v := range x {
		for j, f := range v {
			diff := float64(f) - mu[j]
			sd[j] += diff * diff
		}
	}
	for j := range sd {
		sd[j] = math.Sqrt(sd[j] / float64(n))
		if sd[j] < 1e-9 {
			sd[j] = 1
		}
	}

	// Balanced class weights. They add up to n.
	wPos := float64(n) / (2 * float64(pos))
	wNeg := float64(n) / (2 * float64(neg))

	// w and b work on the scaled features. eff and off turn them into
	// weights on the raw vector: w·((x-mu)/sd) + b = eff·x + off.
	w := make([]float64, d)
	var b float64
	eff := make([]float64, d)
	gw := make([]float64, d)
	mW, vW := make([]float64, d), make([]float64, d)
	var mB, vB float64
	const beta1, beta2, eps = 0.9, 0.999, 1e-8

	for it := 1; it <= opt.Iterations; it++ {
		off := b
		for j := range w {
			eff[j] = w[j] / sd[j]
			off -= w[j] * mu[j] / sd[j]
		}
		for j := range gw {
			gw[j] = 0
		}
		var sumR float64
		for i, v := range x {
			z := off
			for j, f := range v {
				z += eff[j] * float64(f)
			}
			p := sigmoid(z)
			var r float64
			if y[i] {
				r = wPos * (p - 1)
			} else {
				r = wNeg * p
			}
			sumR += r
			for j, f := range v {
				gw[j] += r * float64(f)
			}
		}
		// gw now holds sum(r*x). The gradient on scaled feature j is
		// (sum(r*x_j) - mu_j*sum(r)) / sd_j, averaged over n, plus L2.
		gb := sumR / float64(n)
		t := float64(it)
		c1 := 1 - math.Pow(beta1, t)
		c2 := 1 - math.Pow(beta2, t)
		for j := range w {
			g := (gw[j]-mu[j]*sumR)/sd[j]/float64(n) + opt.L2*w[j]
			mW[j] = beta1*mW[j] + (1-beta1)*g
			vW[j] = beta2*vW[j] + (1-beta2)*g*g
			w[j] -= opt.LearningRate * (mW[j] / c1) / (math.Sqrt(vW[j]/c2) + eps)
		}
		mB = beta1*mB + (1-beta1)*gb
		vB = beta2*vB + (1-beta2)*gb*gb
		b -= opt.LearningRate * (mB / c1) / (math.Sqrt(vB/c2) + eps)
	}

	c := &Classifier{Weights: make([]float64, d), Positives: pos, Negatives: neg, Skipped: skipped}
	c.Bias = b
	for j := range w {
		c.Weights[j] = w[j] / sd[j]
		c.Bias -= w[j] * mu[j] / sd[j]
	}

	scores := make([]float64, n)
	for i, v := range x {
		scores[i] = c.Score(v)
	}
	c.AUCTrain = AUC(scores, y)
	c.Threshold = TopShareThreshold(scores, opt.TopShare)
	return c, nil
}

// TopShareThreshold returns the score that about `share` of the scores reach
// or pass. With share 0.10 it is the 90th percentile.
func TopShareThreshold(scores []float64, share float64) float64 {
	if len(scores) == 0 {
		return 1
	}
	s := append([]float64(nil), scores...)
	sort.Float64s(s)
	// Skip the lowest (1-share) of the scores; the next one is the cut.
	k := int(math.Ceil((1-share)*float64(len(s)) - 1e-9))
	if k < 0 {
		k = 0
	}
	if k >= len(s) {
		k = len(s) - 1
	}
	return s[k]
}

// AUC is the chance that a random positive scores above a random negative
// (0.5 = guessing, 1 = perfect). Ties count as half.
func AUC(scores []float64, y []bool) float64 {
	type pair struct {
		s   float64
		pos bool
	}
	ps := make([]pair, len(scores))
	pos := 0
	for i := range scores {
		ps[i] = pair{scores[i], y[i]}
		if y[i] {
			pos++
		}
	}
	neg := len(scores) - pos
	if pos == 0 || neg == 0 {
		return 0
	}
	sort.Slice(ps, func(a, b int) bool { return ps[a].s < ps[b].s })
	// Sum the ranks of the positives, giving tied scores their average rank.
	var rankSum float64
	for i := 0; i < len(ps); {
		j := i
		for j < len(ps) && ps[j].s == ps[i].s {
			j++
		}
		avg := float64(i+j+1) / 2 // ranks start at 1
		for k := i; k < j; k++ {
			if ps[k].pos {
				rankSum += avg
			}
		}
		i = j
	}
	u := rankSum - float64(pos)*float64(pos+1)/2
	return u / (float64(pos) * float64(neg))
}

func finite(v []float32) bool {
	for _, f := range v {
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return false
		}
	}
	return true
}

func sigmoid(z float64) float64 {
	if z >= 0 {
		return 1 / (1 + math.Exp(-z))
	}
	e := math.Exp(z)
	return e / (1 + e)
}
