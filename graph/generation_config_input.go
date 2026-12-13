package graph

import "github.com/obcode/plexams.go/graph/model"

// generationConfigFromInput copies the settings a client sent into the stored type, field
// by field. It lives outside the resolver file so that a test can check it is complete:
// the eight room-planning fields were missing here from the day they were added, so every
// save -- from whichever page -- wrote them back as zero and an empty roomHeatMode, and
// since the PostgreSQL move such a config could not even be read again (the enum refuses
// an empty value when decoding the stored json).
func generationConfigFromInput(input model.GenerationConfigInput) *model.GenerationConfig {
	return &model.GenerationConfig{
		Iterations:              input.Iterations,
		StartTemp:               input.StartTemp,
		EndTemp:                 input.EndTemp,
		ToleranceMin:            input.ToleranceMin,
		MaxSpanHours:            input.MaxSpanHours,
		WeightMinuteBalance:     input.WeightMinuteBalance,
		WeightBeyondTolerance:   input.WeightBeyondTolerance,
		WeightOverTargetFactor:  input.WeightOverTargetFactor,
		WeightCoverage:          input.WeightCoverage,
		WeightMaxDays:           input.WeightMaxDays,
		WeightPreferExamDays:    input.WeightPreferExamDays,
		WeightDistribution:      input.WeightDistribution,
		WeightDaySpan:           input.WeightDaySpan,
		SlotTimeMode:            input.SlotTimeMode,
		SlotTimeEnforcement:     input.SlotTimeEnforcement,
		SlotTimeWeight:          input.SlotTimeWeight,
		SlotTimeWinterEarliest:  input.SlotTimeWinterEarliest,
		SlotTimeSummerLatest:    input.SlotTimeSummerLatest,
		SlotTimeGradientWeight:  input.SlotTimeGradientWeight,
		ExamAdjacent:            input.ExamAdjacent,
		ExamSameDay:             input.ExamSameDay,
		ExamDayFactor:           input.ExamDayFactor,
		ExamWorstCase:           input.ExamWorstCase,
		ExamRepeatFactor:        input.ExamRepeatFactor,
		ExamAttract:             input.ExamAttract,
		ExamParallelSections:    floatOrZero(input.ExamParallelSections),
		ExamSlotLoad:            input.ExamSlotLoad,
		ExamLoadThreshold:       input.ExamLoadThreshold,
		ExamUnplaced:            input.ExamUnplaced,
		ExamCrossCampus:         input.ExamCrossCampus,
		ExamTbauFill:            input.ExamTbauFill,
		ExamHole:                input.ExamHole,
		ExamClosenessFalloffMin: input.ExamClosenessFalloffMin,
		PreplanCapacityFactor:   input.PreplanCapacityFactor,
		TbauReductionPercent:    input.TbauReductionPercent,
		TbauBorrowSeats:         input.TbauBorrowSeats,
		ExamCorrectionExamer:    input.ExamCorrectionExamer,
		ExamCorrectionEnd:       input.ExamCorrectionEnd,
		ExamCorrectionEndDays:   input.ExamCorrectionEndDays,
		RoomHeatMode:            input.RoomHeatMode,
		RoomUnplaced:            input.RoomUnplaced,
		RoomBuffer:              input.RoomBuffer,
		RoomSplit:               input.RoomSplit,
		RoomCompaction:          input.RoomCompaction,
		RoomHeatFloor:           input.RoomHeatFloor,
		RoomChurn:               input.RoomChurn,
		RoomHeatBaselineHour:    input.RoomHeatBaselineHour,
	}
}

// floatOrZero dereferences an optional input float; nil (omitted) becomes 0, which the
// config backfill then replaces with the tuned default.
func floatOrZero(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}
