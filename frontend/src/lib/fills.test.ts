import test from 'node:test'
import assert from 'node:assert/strict'
import {
  FILL_DELAY_MAX,
  FILL_DEFAULT_HORIZ,
  FILL_DEFAULT_LOWCUT,
  FILL_DEFAULT_VERT,
  FILL_GAIN_MAX,
  FILL_GAIN_MIN,
  FILL_LOUD_AS_SUGGESTED_TEXT,
  FILL_LOUD_WARN_TEXT,
  areAllFillsMuted,
  buildFillSuggestKey,
  clampFillDelay,
  clampFillGain,
  clampFillHoriz,
  clampFillLowCut,
  clampFillVert,
  clampFillX,
  clampFillY,
  clampFillZ,
  clearAllMuteAndSolo,
  computeFillMinusMainDb,
  fillLayoutKey,
  fillsOfKind,
  getCoverageHint,
  sanitizeVenueSolo,
  replaceFillsOfKind,
  getFillDelayWarnings,
  getFillLoudWarning,
  isFillAudible,
  isMainAudible,
  isSubAudible,
  isSystemMuteOrSoloActive,
  parseAndClampFillField,
  parseFillNumber,
  sanitizeFillInput,
  toggleVenueSolo,
  type FillLike,
  type FillSuggestKeyProject,
} from './fills.ts'

function sampleFill(over: Partial<FillLike> = {}): FillLike {
  return {
    id: 'FF1',
    x: -2,
    y: 0,
    z: 1.4,
    aimYawDeg: 0,
    aimTiltDeg: -2,
    input: 'mono',
    gainDb: -3,
    delayMs: 12,
    lowCutHz: 120,
    horizDeg: 100,
    vertDeg: 60,
    muted: false,
    ...over,
  }
}

test('parse and clamp fill fields match Go normalizeFills bounds', () => {
  assert.equal(parseFillNumber(''), null)
  assert.equal(parseFillNumber('   '), null)
  assert.equal(parseFillNumber('abc'), null)
  assert.equal(parseFillNumber('NaN'), null)
  assert.equal(parseFillNumber('Infinity'), null)
  assert.equal(parseFillNumber('-3.5'), -3.5)

  assert.equal(clampFillGain(-100), FILL_GAIN_MIN)
  assert.equal(clampFillGain(100), FILL_GAIN_MAX)
  assert.equal(clampFillGain(Number.NaN), 0)
  assert.equal(clampFillDelay(-5), 0)
  assert.equal(clampFillDelay(999), FILL_DELAY_MAX)
  assert.equal(clampFillLowCut(0), FILL_DEFAULT_LOWCUT)
  assert.equal(clampFillLowCut(5), 20)
  assert.equal(clampFillLowCut(1000), 500)
  assert.equal(clampFillHoriz(0), FILL_DEFAULT_HORIZ)
  assert.equal(clampFillHoriz(10), 20)
  assert.equal(clampFillHoriz(300), 180)
  assert.equal(clampFillVert(0), FILL_DEFAULT_VERT)
  assert.equal(clampFillVert(10), 20)
  assert.equal(clampFillVert(300), 180)

  assert.equal(clampFillX(-100, 80), -40)
  assert.equal(clampFillX(100, 80), 40)
  assert.equal(clampFillY(-20, 70), -6)
  assert.equal(clampFillY(100, 70), 70)
  assert.equal(clampFillZ(-2, 25), 0)
  assert.equal(clampFillZ(30, 25), 25)

  assert.equal(parseAndClampFillField('gainDb', '', { widthM: 80, depthM: 70 }), null)
  assert.equal(parseAndClampFillField('gainDb', '50', { widthM: 80, depthM: 70 }), 12)
  assert.equal(parseAndClampFillField('delayMs', '-3', { widthM: 80, depthM: 70 }), 0)
  assert.equal(parseAndClampFillField('lowCutHz', '0', { widthM: 80, depthM: 70 }), 120)
  assert.equal(parseAndClampFillField('aimYawDeg', '270', { widthM: 80, depthM: 70 }), 180)
  assert.equal(parseAndClampFillField('aimTiltDeg', '-120', { widthM: 80, depthM: 70 }), -90)

  assert.equal(sanitizeFillInput('left'), 'left')
  assert.equal(sanitizeFillInput('right'), 'right')
  assert.equal(sanitizeFillInput('unknown'), 'mono')
})

test('mute and solo helpers match Go rules and clear safely', () => {
  const f1 = sampleFill({ id: 'FF1', muted: false })
  const f2 = sampleFill({ id: 'FF2', muted: true })
  const base = { speakers: [{ x: -1, y: 0, z: 5 }], fills: [f1, f2], mainMuted: false, subMuted: false, solo: '' }

  assert.equal(isSystemMuteOrSoloActive({ ...base, fills: [f1] }), false)
  assert.equal(isSystemMuteOrSoloActive(base), true) // f2 muted
  assert.equal(isSystemMuteOrSoloActive({ ...base, fills: [], mainMuted: true }), true)
  assert.equal(isSystemMuteOrSoloActive({ ...base, fills: [], subMuted: true }), true)
  assert.equal(isSystemMuteOrSoloActive({ ...base, fills: [], solo: 'main' }), true)
  assert.equal(areAllFillsMuted(base, 'front'), false)
  assert.equal(areAllFillsMuted({ ...base, fills: [f2] }, 'front'), true)
  assert.equal(areAllFillsMuted({ ...base, fills: [f2] }, 'side'), false)
  assert.equal(areAllFillsMuted({ ...base, fills: [] }, 'front'), false)

  assert.equal(isMainAudible(base), true)
  assert.equal(isMainAudible({ ...base, mainMuted: true, solo: 'main' }), true)
  assert.equal(isMainAudible({ ...base, solo: 'fill' }), false)
  assert.equal(isSubAudible(base, 'on'), true)
  assert.equal(isSubAudible(base, 'off'), false)
  assert.equal(isSubAudible({ ...base, subMuted: true, solo: 'sub' }, 'on'), true)
  assert.equal(isFillAudible(base, f1), true)
  assert.equal(isFillAudible(base, f2), false)
  assert.equal(isFillAudible({ ...base, solo: 'fill' }, f2), true)
  assert.equal(isFillAudible({ ...base, solo: 'main' }, f1), false)

  assert.equal(toggleVenueSolo('', 'main'), 'main')
  assert.equal(toggleVenueSolo('main', 'main'), '')
  assert.equal(toggleVenueSolo('main', 'fill'), 'fill')

  const dirty = { mainMuted: true, subMuted: true, solo: 'fill', fills: [f1, f2] }
  const cleared = clearAllMuteAndSolo(dirty)
  assert.equal(cleared.mainMuted, false)
  assert.equal(cleared.subMuted, false)
  assert.equal(cleared.solo, '')
  assert.deepEqual(cleared.fills.map((f) => f.muted), [false, false])
  // does not mutate original
  assert.equal(dirty.mainMuted, true)
  assert.equal(dirty.fills[1].muted, true)
})

test('delay and loudness warnings trigger at exact thresholds', () => {
  // Drift >= 2 ms
  const normal = { delayMs: 12, rawDelayMs: 12, shortfallMs: 0, negative: false, capped: false }
  assert.equal(getFillDelayWarnings(13.9, normal).length, 0)
  const drift = getFillDelayWarnings(14.0, normal)
  assert.equal(drift.length, 1)
  assert.equal(drift[0].kind, 'drift')

  // Negative
  const neg = { delayMs: 0, rawDelayMs: -4.2, shortfallMs: 4.2, negative: true, capped: false }
  const negW = getFillDelayWarnings(0, neg)
  assert.equal(negW.length, 1)
  assert.equal(negW[0].kind, 'negative')
  assert.ok(negW[0].message.includes('4.2'))

  // Capped
  const cap = { delayMs: FILL_DELAY_MAX, rawDelayMs: 515.5, shortfallMs: 0, negative: false, capped: true }
  const capW = getFillDelayWarnings(FILL_DELAY_MAX, cap)
  assert.equal(capW.length, 1)
  assert.equal(capW[0].kind, 'capped')
  assert.ok(capW[0].message.includes('500'))

  // Loudness > 6 dB (uses Go-computed currentFillMinusMainDb / hasCurrentFillDb)
  const gainSug = {
    gainDb: -6,
    rawGainDb: -6,
    capped: false,
    mainDb: -20,
    centerMainDb: 0,
    fillZeroDb: -7,
    fillMinusMainDb: -3, // 提案ゲイン適用後は -3 dB でも、現在値が 7 dB なら注意を出す
    currentFillMinusMainDb: 7,
    hasCurrentFillDb: true,
  }
  assert.equal(computeFillMinusMainDb(gainSug), 7)
  assert.equal(getFillLoudWarning(gainSug, 'front'), FILL_LOUD_WARN_TEXT)
  assert.equal(getFillLoudWarning({ ...gainSug, currentFillMinusMainDb: 6 }, 'front'), '')
  assert.equal(computeFillMinusMainDb({ ...gainSug, currentFillMinusMainDb: 12, hasCurrentFillDb: false }), null)
  assert.equal(getFillLoudWarning({ ...gainSug, currentFillMinusMainDb: 12, hasCurrentFillDb: false }, 'front'), '')
})

test('buildFillSuggestKey tracks gainDb and muted while ignoring delayMs', () => {
  const p: FillSuggestKeyProject = {
    venue: {
      preset: 'arena',
      speakers: [{ x: -12, y: 0, z: 8, aimYawDeg: -5, aimTiltDeg: -10 }],
      fills: [sampleFill()],
    },
    spatial: {
      distanceRolloff: 0.55,
      airAbsorption: 1,
      airCompensation: 0.5,
      airCompensationMaxDb: 9,
      paDirectivity: 'horn',
      paHorizDeg: 90,
      paVertDeg: 60,
      arrayElements: 8,
      arrayLengthM: 2.4,
      arraySplayDeg: 4,
    },
  }
  const k0 = buildFillSuggestKey(p)
  assert.equal(
    buildFillSuggestKey({
      ...p,
      venue: { ...p.venue, fills: [sampleFill({ delayMs: 50 })] },
    }),
    k0,
  )
  assert.notEqual(
    buildFillSuggestKey({
      ...p,
      venue: { ...p.venue, fills: [sampleFill({ gainDb: -12 })] },
    }),
    k0,
  )
  assert.notEqual(
    buildFillSuggestKey({
      ...p,
      venue: { ...p.venue, fills: [sampleFill({ muted: true })] },
    }),
    k0,
  )
  assert.notEqual(
    buildFillSuggestKey({
      ...p,
      venue: { ...p.venue, fills: [sampleFill({ x: -3 })] },
    }),
    k0,
  )
  assert.notEqual(
    buildFillSuggestKey({
      ...p,
      venue: { ...p.venue, fills: [sampleFill({ lowCutHz: 200 })] },
    }),
    k0,
  )
  assert.equal(buildFillSuggestKey({ ...p, venue: { ...p.venue, fills: [] } }), '')

  // fillLayoutKey detects venue preset or main speaker changes
  const lk0 = fillLayoutKey(p)
  assert.notEqual(fillLayoutKey({ venue: { ...p.venue, preset: 'hall' } }), lk0)
  assert.notEqual(fillLayoutKey({ venue: { ...p.venue, speakers: [{ x: -10, y: 0, z: 8, aimYawDeg: -5, aimTiltDeg: -10 }] } }), lk0)
  assert.equal(fillLayoutKey({ venue: { preset: p.venue.preset, speakers: p.venue.speakers } }), lk0)
})

test('side arrays are separated from front fills', () => {
  const ff = sampleFill({ id: 'FF1', kind: 'front' })
  const old = sampleFill({ id: 'FF2' }) // kind が無い古い値はフロントフィル
  const sl = sampleFill({ id: 'SL', kind: 'side' })
  const venue = { speakers: [{ x: 0, y: 0, z: 5 }], fills: [sl, ff, old] }
  assert.deepEqual(fillsOfKind(venue.fills, 'front').map((f) => f.id), ['FF1', 'FF2'])
  assert.deepEqual(replaceFillsOfKind(venue.fills, 'front', []).map((f) => f.id), ['SL'])
  assert.deepEqual(replaceFillsOfKind([sl], 'front', [ff]).map((f) => f.id), ['FF1', 'SL'])

  assert.equal(isFillAudible({ ...venue, solo: 'side' }, sl), true)
  assert.equal(isFillAudible({ ...venue, solo: 'side' }, ff), false)
  assert.equal(isFillAudible({ ...venue, solo: 'fill' }, sl), false)
  assert.equal(isFillAudible({ ...venue, solo: 'fill' }, old), true)
})

test('side array loudness is judged against the suggestion, and coverage hint uses the edge level', () => {
  const sug = { gainDb: 6, rawGainDb: 6, capped: false, mainDb: -8, centerMainDb: 0, fillZeroDb: -9, fillMinusMainDb: 5, currentFillMinusMainDb: 11, hasCurrentFillDb: true }
  assert.equal(getFillLoudWarning(sug, 'side'), '')
  assert.notEqual(getFillLoudWarning({ ...sug, currentFillMinusMainDb: 11.5 }, 'side'), '')
  assert.equal(getCoverageHint(sug, 'side'), '')
  assert.notEqual(getCoverageHint({ ...sug, mainDb: -3.4 }, 'side'), '')
  assert.equal(getCoverageHint(null, 'side'), '')
})

test('delay speakers are a separate kind', () => {
  const ff = sampleFill({ id: 'FF1', kind: 'front' })
  const sl = sampleFill({ id: 'SL', kind: 'side' })
  const dl = sampleFill({ id: 'DL1', kind: 'delay' })
  assert.deepEqual(replaceFillsOfKind([ff, dl], 'side', [sl]).map((f) => f.id), ['FF1', 'SL', 'DL1'])
  const venue = { speakers: [{ x: 0, y: 0, z: 5 }], fills: [ff, sl, dl] }
  assert.deepEqual(venue.fills.map((f) => isFillAudible({ ...venue, solo: 'delay' }, f)), [false, false, true])
  assert.equal(isFillAudible({ ...venue, solo: 'fill' }, dl), false)
  assert.equal(sanitizeVenueSolo('delay'), 'delay')

  const sug = { gainDb: 0, rawGainDb: 0, capped: false, mainDb: -6, centerMainDb: 0, fillZeroDb: -6, fillMinusMainDb: 0, currentFillMinusMainDb: 7, hasCurrentFillDb: true }
  assert.notEqual(getFillLoudWarning(sug, 'delay'), '')
  assert.equal(getFillLoudWarning({ ...sug, currentFillMinusMainDb: 5 }, 'delay'), '')
  assert.equal(getCoverageHint(sug, 'delay'), '')
  assert.notEqual(getCoverageHint({ ...sug, mainDb: -2 }, 'delay'), '')
  assert.equal(getCoverageHint({ ...sug, mainDb: -2 }, 'front'), '')
})

test('フロントフィルが提案どおりの音量なら、大きすぎるという警告ではなく会場の説明を出す', () => {
  const sug = { gainDb: -7.2, mainDb: -13.7, fillMinusMainDb: 10.7, currentFillMinusMainDb: 10.7, hasCurrentFillDb: true, rawGainDb: -7.2, capped: false, centerMainDb: 0, fillZeroDb: 4.2, clamped: false, unavailable: false }
  assert.equal(getFillLoudWarning(sug, 'front'), FILL_LOUD_AS_SUGGESTED_TEXT)
  assert.equal(getFillLoudWarning({ ...sug, currentFillMinusMainDb: 14 }, 'front'), FILL_LOUD_WARN_TEXT)
  assert.equal(getFillLoudWarning({ ...sug, fillMinusMainDb: 2.7 }, 'front'), FILL_LOUD_WARN_TEXT)
})
