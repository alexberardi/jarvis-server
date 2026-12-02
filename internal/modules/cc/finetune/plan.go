package finetune

import "math"

// Student is a base model a household may train an adapter for: one on the proven list
// (SPEC-tuned-models.md TM6), with what its job needs and how long one took.
type Student struct {
	HFBase string // the Hugging Face weights train.py trains on
	GPU    string // the RunPod GPU type its job ran on
	// Minutes a job takes: Fixed (pod start, image pull, the teacher coming up) plus PerTool for
	// each of the node's tools (writing, scoring and answering its requests, and training on them).
	Fixed, PerTool float64
}

// Students is the proven list, by catalog id. qwen3-4b: the 2026-12-01 run (20 tools, A40):
// about 65 min of steps, 41 of them training, plus pod setup.
// shortcut: one measured run per student; refine Fixed/PerTool from the jobs' own timings once
// households run them.
var Students = map[string]Student{
	"qwen3-4b": {HFBase: "Qwen/Qwen3-4B", GPU: "NVIDIA A40", Fixed: 15, PerTool: 2.8},
}

// Teacher is the model that writes and answers the job's requests on the pod (job.sh).
const Teacher = "gemma-4-26b-a4b"

// Job is job.json, the job's settings as job.sh reads them.
type Job struct {
	Student        string `json:"student"`
	HFBase         string `json:"hf_base"`
	Teacher        string `json:"teacher"`
	TrainPerTool   int    `json:"train_per_tool"`
	HeldoutPerTool int    `json:"heldout_per_tool"`
	Repeats        int    `json:"repeats"`
}

// NewJob is a job for a student on the proven list, with job.sh's measured defaults.
func NewJob(catalogID string, s Student) Job {
	return Job{Student: catalogID, HFBase: s.HFBase, Teacher: Teacher, TrainPerTool: 12, HeldoutPerTool: 4, Repeats: 3}
}

// Estimate is what a job should take and cost, and its default spend cap (TM5: 1.5× the cost).
type Estimate struct {
	Minutes int     `json:"minutes"`
	USD     float64 `json:"usd"`
	CapUSD  float64 `json:"cap_usd"`
	GPU     string  `json:"gpu"`
	PerHour float64 `json:"usd_per_hour"`
}

// Estimated is a student's estimate for a node with the given number of tools, at a GPU price.
func Estimated(s Student, tools int, perHour float64) Estimate {
	min := s.Fixed + s.PerTool*float64(tools)
	usd := min / 60 * perHour
	return Estimate{Minutes: int(math.Ceil(min)), USD: cents(usd), CapUSD: cents(usd * 1.5), GPU: s.GPU, PerHour: perHour}
}

// MaxSeconds is how long a pod may run before it removes itself (JOB_MAX_SECONDS): the time the
// cap buys at the pod's price, so the limit holds on RunPod's side if jarvisd goes away (TM5).
func MaxSeconds(capUSD, perHour float64) int {
	if perHour <= 0 {
		return 0
	}
	return int(capUSD / perHour * 3600)
}

func cents(v float64) float64 { return math.Ceil(v*100) / 100 }
