package plexams

import (
	"context"
	"fmt"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/examplan"
	"github.com/obcode/plexams.go/plexams/invigplan"
	"github.com/obcode/plexams.go/plexams/roomplan"
	"github.com/spf13/viper"
)

// GenerationConfig returns the global generation config. When none is stored yet it
// falls back to the package defaults, seeded from the config file (viper) for
// backwards compatibility.
func (p *Plexams) GenerationConfig(ctx context.Context) (*model.GenerationConfig, error) {
	cfg, err := p.dbClient.GetGenerationConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg != nil {
		fillSlotTimeDefaults(cfg)   // backfill fields absent from an older stored config
		fillExamWeightDefaults(cfg) // backfill the examplan/preplan solver weights
		fillRoomWeightDefaults(cfg) // backfill the roomplan solver weights + heat mode
		return cfg, nil
	}
	cfg = defaultGenerationConfig()
	fillExamWeightDefaults(cfg) // sets the T-building reduction default as well
	return cfg, nil
}

// fillRoomWeightDefaults seeds the room-plan (roomplan) solver weights and heat mode for a
// stored config that predates them (all zero → treated as "unset"). RoomUnplaced is the
// sentinel: its tuned default is far from 0, so a stored 0 means the whole room-weight group
// is missing and gets backfilled from the defaults.
func fillRoomWeightDefaults(cfg *model.GenerationConfig) {
	if cfg.RoomUnplaced == 0 {
		w := roomplan.DefaultWeights()
		cfg.RoomUnplaced = w.Unplaced
		cfg.RoomBuffer = w.Buffer
		cfg.RoomSplit = w.Split
		cfg.RoomCompaction = w.Compaction
		cfg.RoomHeatFloor = w.HeatFloor
		cfg.RoomChurn = w.Churn
		cfg.RoomHeatBaselineHour = w.HeatBaselineHour
	}
	if cfg.RoomHeatMode == "" {
		cfg.RoomHeatMode = model.RoomHeatConstraintModeAuto
	}
}

// fillExamWeightDefaults seeds the Terminplan (examplan) solver weights and the pre-plan
// capacity factor for a stored config that predates them (all zero → treated as "unset").
// ExamAdjacent is the sentinel: its tuned default is far from 0, so a stored 0 means the
// whole exam-weight group is missing and gets backfilled from the tuned defaults.
func fillExamWeightDefaults(cfg *model.GenerationConfig) {
	if cfg.ExamAdjacent == 0 {
		w := examplan.DefaultWeights()
		cfg.ExamAdjacent = w.Adjacent
		cfg.ExamSameDay = w.SameDay
		cfg.ExamDayFactor = w.DayFactor
		cfg.ExamWorstCase = w.WorstCase
		cfg.ExamRepeatFactor = w.RepeatFactor
		cfg.ExamAttract = w.Attract
		cfg.ExamSlotLoad = w.SlotLoad
		cfg.ExamLoadThreshold = w.LoadThreshold
		cfg.ExamUnplaced = w.Unplaced
		cfg.ExamCrossCampus = w.CrossCampus
		cfg.ExamTbauFill = w.TbauFill
		cfg.ExamHole = w.Hole
		cfg.ExamClosenessFalloffMin = w.ClosenessFalloffMin
	}
	if cfg.ExamParallelSections == 0 { // added after the exam-weight group
		cfg.ExamParallelSections = examplan.DefaultWeights().Section
	}
	if cfg.PreplanCapacityFactor == 0 {
		cfg.PreplanCapacityFactor = preplanCapacityFactor
	}
	if cfg.TbauReductionPercent == nil {
		pct := defaultTbauReductionPercent
		cfg.TbauReductionPercent = &pct
	}
	if cfg.TbauBorrowSeats == nil {
		n := defaultTbauBorrowSeats
		cfg.TbauBorrowSeats = &n
	}
	fillCorrectionDefaults(cfg)
}

// fillCorrectionDefaults sets the correction-load weights of a config that predates them.
// They are pointers because 0 means "off", not "missing".
func fillCorrectionDefaults(cfg *model.GenerationConfig) {
	w := examplan.DefaultWeights()
	if cfg.ExamCorrectionExamer == nil {
		v := w.CorrectionPair
		cfg.ExamCorrectionExamer = &v
	}
	if cfg.ExamCorrectionEnd == nil {
		v := w.CorrectionEnd
		cfg.ExamCorrectionEnd = &v
	}
	if cfg.ExamCorrectionEndDays == nil {
		v := w.CorrectionEndDays
		cfg.ExamCorrectionEndDays = &v
	}
}

// maxCorrectionEndDays caps the "late" days at the end of the period; the whole period
// is about 15 exam days.
const maxCorrectionEndDays = 30

// keepStoredCorrection fills the correction settings a client did not send from the
// stored config (an older GUI must not reset them) and validates the others.
func (p *Plexams) keepStoredCorrection(ctx context.Context, cfg *model.GenerationConfig) error {
	if cfg.ExamCorrectionExamer == nil || cfg.ExamCorrectionEnd == nil || cfg.ExamCorrectionEndDays == nil {
		stored, err := p.GenerationConfig(ctx)
		if err != nil || stored == nil {
			stored = &model.GenerationConfig{}
		}
		fillCorrectionDefaults(stored)
		if cfg.ExamCorrectionExamer == nil {
			cfg.ExamCorrectionExamer = stored.ExamCorrectionExamer
		}
		if cfg.ExamCorrectionEnd == nil {
			cfg.ExamCorrectionEnd = stored.ExamCorrectionEnd
		}
		if cfg.ExamCorrectionEndDays == nil {
			cfg.ExamCorrectionEndDays = stored.ExamCorrectionEndDays
		}
	}
	if *cfg.ExamCorrectionExamer < 0 || *cfg.ExamCorrectionEnd < 0 {
		return apierr.New(apierr.CodeInvalidInput, "Die Gewichte für die Korrekturlast dürfen nicht negativ sein; 0 schaltet sie ab.")
	}
	if *cfg.ExamCorrectionEndDays < 0 || *cfg.ExamCorrectionEndDays > maxCorrectionEndDays {
		return apierr.New(apierr.CodeInvalidInput, fmt.Sprintf("Die Zahl der späten Prüfungstage muss zwischen 0 und %d liegen.", maxCorrectionEndDays))
	}
	return nil
}

// defaultTbauBorrowSeats is the largest SEB overflow of one start time that stays in the
// T-building by default and takes seats from the reserve: for up to three students nobody
// opens an R-building lab (a room, an invigilator, an examiner in two buildings).
const defaultTbauBorrowSeats = 3

// maxTbauBorrowSeats caps the setting. The reserve itself is the real limit (see
// tbauBorrowableSeats); this only keeps a typo from reading like a sensible value.
const maxTbauBorrowSeats = 20

// tbauBorrowableSeats is the number of SEB seats a T-building room may give from its
// reserve to keep a small overflow out of the R-building: at most half of the seats kept
// free (rounded down, so a reserve of one seat is never touched), and never more than the
// room has SEB seats beyond the usable ones.
func tbauBorrowableSeats(seats, usable, sebSeats, sebUsable int) int {
	n := (seats - usable) / 2
	if d := sebSeats - sebUsable; d < n {
		n = d
	}
	if n < 0 {
		return 0
	}
	return n
}

// tbauBorrowSeats reads the setting, falling back to the default when the config cannot
// be read.
func (p *Plexams) tbauBorrowSeats(ctx context.Context) int {
	cfg, err := p.GenerationConfig(ctx)
	if err != nil || cfg == nil || cfg.TbauBorrowSeats == nil {
		return defaultTbauBorrowSeats
	}
	n := *cfg.TbauBorrowSeats
	if n < 0 {
		return 0
	}
	if n > maxTbauBorrowSeats {
		return maxTbauBorrowSeats
	}
	return n
}

// defaultTbauReductionPercent is the share of every T-building room kept free by default:
// a growing number of the computers there do not work, so a room is never planned full.
const defaultTbauReductionPercent = 10

// maxTbauReductionPercent caps the setting; beyond it the rooms would be next to useless
// and a typo (e.g. 100) would silently make every EXaHM exam unplaceable.
const maxTbauReductionPercent = 90

// tbauUsableSeats is the number of seats of a T-building room that planning may use when
// reductionPercent of every room is kept free. Rounded down per room, so the reserve is
// never smaller than asked for; a room with seats keeps at least one.
func tbauUsableSeats(seats, reductionPercent int) int {
	if seats <= 0 {
		return 0
	}
	if reductionPercent <= 0 {
		return seats
	}
	if reductionPercent > maxTbauReductionPercent {
		reductionPercent = maxTbauReductionPercent
	}
	usable := seats * (100 - reductionPercent) / 100
	if usable < 1 {
		usable = 1
	}
	return usable
}

// tbauReductionPercent reads the setting, falling back to the default when the config
// cannot be read.
func (p *Plexams) tbauReductionPercent(ctx context.Context) int {
	cfg, err := p.GenerationConfig(ctx)
	if err != nil || cfg == nil || cfg.TbauReductionPercent == nil {
		return defaultTbauReductionPercent
	}
	pct := *cfg.TbauReductionPercent
	if pct < 0 {
		return 0
	}
	if pct > maxTbauReductionPercent {
		return maxTbauReductionPercent
	}
	return pct
}

// examScheduleWeights builds the examplan solver weights from the generation config
// (TimeOfDay is set separately by the caller from the per-semester start-time severity).
func examScheduleWeights(cfg *model.GenerationConfig) examplan.Weights {
	w := examplan.DefaultWeights()
	if cfg == nil {
		return w
	}
	w.Adjacent = cfg.ExamAdjacent
	w.SameDay = cfg.ExamSameDay
	w.DayFactor = cfg.ExamDayFactor
	w.WorstCase = cfg.ExamWorstCase
	w.RepeatFactor = cfg.ExamRepeatFactor
	w.Attract = cfg.ExamAttract
	if cfg.ExamParallelSections > 0 {
		w.Section = cfg.ExamParallelSections
	}
	w.SlotLoad = cfg.ExamSlotLoad
	w.LoadThreshold = cfg.ExamLoadThreshold
	w.Unplaced = cfg.ExamUnplaced
	w.CrossCampus = cfg.ExamCrossCampus
	w.TbauFill = cfg.ExamTbauFill
	w.Hole = cfg.ExamHole
	w.ClosenessFalloffMin = cfg.ExamClosenessFalloffMin
	if cfg.ExamCorrectionExamer != nil {
		w.CorrectionPair = *cfg.ExamCorrectionExamer
	}
	if cfg.ExamCorrectionEnd != nil {
		w.CorrectionEnd = *cfg.ExamCorrectionEnd
	}
	if cfg.ExamCorrectionEndDays != nil {
		w.CorrectionEndDays = *cfg.ExamCorrectionEndDays
	}
	return w
}

// fillSlotTimeDefaults sets sensible defaults for the start-time-avoidance fields when a
// stored config predates them (so an existing DB keeps the AUTO-by-semester behaviour
// instead of decoding to a zero-valued, effectively-OFF config).
func fillSlotTimeDefaults(cfg *model.GenerationConfig) {
	if cfg.SlotTimeMode == "" {
		cfg.SlotTimeMode = model.SlotTimeConstraintModeAuto
	}
	if cfg.SlotTimeEnforcement == "" {
		cfg.SlotTimeEnforcement = model.SlotTimeConstraintEnforcementHard
	}
	if cfg.SlotTimeWeight == 0 {
		cfg.SlotTimeWeight = defaultSlotTimeWeight
	}
	if cfg.SlotTimeGradientWeight == 0 {
		cfg.SlotTimeGradientWeight = defaultSlotTimeGradientWeight
	}
	if cfg.SlotTimeWinterEarliest == "" {
		cfg.SlotTimeWinterEarliest = defaultSlotTimeWinterEarliest
	}
	if cfg.SlotTimeSummerLatest == "" {
		cfg.SlotTimeSummerLatest = defaultSlotTimeSummerLatest
	}
}

// SetGenerationConfig stores the global generation config.
func (p *Plexams) SetGenerationConfig(ctx context.Context, cfg *model.GenerationConfig) (*model.GenerationConfig, error) {
	if cfg.TbauReductionPercent == nil {
		// a client that does not know the field yet must not reset it
		pct := p.tbauReductionPercent(ctx)
		cfg.TbauReductionPercent = &pct
	} else if *cfg.TbauReductionPercent < 0 || *cfg.TbauReductionPercent > maxTbauReductionPercent {
		return nil, apierr.New(apierr.CodeInvalidInput, fmt.Sprintf("Der T-Bau-Abzug muss zwischen 0 und %d Prozent liegen.", maxTbauReductionPercent))
	}
	if cfg.TbauBorrowSeats == nil {
		n := p.tbauBorrowSeats(ctx)
		cfg.TbauBorrowSeats = &n
	} else if *cfg.TbauBorrowSeats < 0 || *cfg.TbauBorrowSeats > maxTbauBorrowSeats {
		return nil, apierr.New(apierr.CodeInvalidInput, fmt.Sprintf("Der kleine Überlauf, der im T-Bau bleiben darf, muss zwischen 0 und %d Plätzen liegen.", maxTbauBorrowSeats))
	}
	if err := p.keepStoredCorrection(ctx, cfg); err != nil {
		return nil, err
	}
	// Never store what cannot be read back: an empty heat mode is not a valid enum value,
	// and decoding the stored json would fail on it from then on.
	fillRoomWeightDefaults(cfg)
	if err := p.dbClient.SetGenerationConfig(ctx, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// defaultGenerationConfig builds the generation config from the invigplan defaults,
// overlaid with any values still present in the config file (legacy seed).
func defaultGenerationConfig() *model.GenerationConfig {
	opts := invigplan.DefaultOptions()
	w := invigplan.DefaultWeights()

	cfg := &model.GenerationConfig{
		Iterations:             opts.Iterations,
		StartTemp:              opts.StartTemp,
		EndTemp:                opts.EndTemp,
		ToleranceMin:           60,
		MaxSpanHours:           0,
		WeightMinuteBalance:    w.MinuteBalance,
		WeightBeyondTolerance:  w.BeyondTolerance,
		WeightOverTargetFactor: w.OverTargetFactor,
		WeightCoverage:         w.Coverage,
		WeightMaxDays:          w.MaxDays,
		WeightPreferExamDays:   w.PreferExamDays,
		WeightDistribution:     w.Distribution,
		WeightDaySpan:          w.DaySpan,
		SlotTimeMode:           model.SlotTimeConstraintModeAuto,
		SlotTimeEnforcement:    model.SlotTimeConstraintEnforcementHard,
		SlotTimeWeight:         defaultSlotTimeWeight,
		SlotTimeGradientWeight: defaultSlotTimeGradientWeight,
		SlotTimeWinterEarliest: defaultSlotTimeWinterEarliest,
		SlotTimeSummerLatest:   defaultSlotTimeSummerLatest,
	}
	fillExamWeightDefaults(cfg) // seed the examplan/preplan solver weights from the tuned defaults
	fillRoomWeightDefaults(cfg) // seed the roomplan solver weights + heat mode from the defaults

	// legacy seed from the config file
	if viper.IsSet("invigilation.optimizer.iterations") {
		cfg.Iterations = viper.GetInt("invigilation.optimizer.iterations")
	}
	if viper.IsSet("invigilation.optimizer.startTemp") {
		cfg.StartTemp = viper.GetFloat64("invigilation.optimizer.startTemp")
	}
	if viper.IsSet("invigilation.optimizer.endTemp") {
		cfg.EndTemp = viper.GetFloat64("invigilation.optimizer.endTemp")
	}
	if viper.IsSet("invigilation.optimizer.tolerance") {
		cfg.ToleranceMin = viper.GetInt("invigilation.optimizer.tolerance")
	}
	if viper.IsSet("invigilation.optimizer.maxSpanHours") {
		cfg.MaxSpanHours = viper.GetFloat64("invigilation.optimizer.maxSpanHours")
	}
	if viper.IsSet("invigilation.optimizer.weights.minuteBalance") {
		cfg.WeightMinuteBalance = viper.GetFloat64("invigilation.optimizer.weights.minuteBalance")
	}
	if viper.IsSet("invigilation.optimizer.weights.beyondTolerance") {
		cfg.WeightBeyondTolerance = viper.GetFloat64("invigilation.optimizer.weights.beyondTolerance")
	}
	if viper.IsSet("invigilation.optimizer.weights.overTargetFactor") {
		cfg.WeightOverTargetFactor = viper.GetFloat64("invigilation.optimizer.weights.overTargetFactor")
	}
	if viper.IsSet("invigilation.optimizer.weights.coverage") {
		cfg.WeightCoverage = viper.GetFloat64("invigilation.optimizer.weights.coverage")
	}
	if viper.IsSet("invigilation.optimizer.weights.maxDays") {
		cfg.WeightMaxDays = viper.GetFloat64("invigilation.optimizer.weights.maxDays")
	}
	if viper.IsSet("invigilation.optimizer.weights.preferExamDays") {
		cfg.WeightPreferExamDays = viper.GetFloat64("invigilation.optimizer.weights.preferExamDays")
	}
	if viper.IsSet("invigilation.optimizer.weights.distribution") {
		cfg.WeightDistribution = viper.GetFloat64("invigilation.optimizer.weights.distribution")
	}
	if viper.IsSet("invigilation.optimizer.weights.daySpan") {
		cfg.WeightDaySpan = viper.GetFloat64("invigilation.optimizer.weights.daySpan")
	}

	return cfg
}

// generationTimelagMin returns the configured room/invigilation turnaround (minutes)
// from the semester config, falling back to the default when unset.
func (p *Plexams) generationTimelagMin(_ context.Context) int {
	if p.semesterConfig != nil && p.semesterConfig.TimelagMin > 0 {
		return p.semesterConfig.TimelagMin
	}
	return defaultTimelagMin
}

// optimizerWeights maps the generation config to invigplan.Weights.
func optimizerWeights(cfg *model.GenerationConfig) invigplan.Weights {
	return invigplan.Weights{
		MinuteBalance:    cfg.WeightMinuteBalance,
		BeyondTolerance:  cfg.WeightBeyondTolerance,
		Coverage:         cfg.WeightCoverage,
		MaxDays:          cfg.WeightMaxDays,
		PreferExamDays:   cfg.WeightPreferExamDays,
		Distribution:     cfg.WeightDistribution,
		DaySpan:          cfg.WeightDaySpan,
		OverTargetFactor: cfg.WeightOverTargetFactor,
	}
}
