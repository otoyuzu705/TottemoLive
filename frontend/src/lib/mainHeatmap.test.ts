import test from 'node:test'
import assert from 'node:assert/strict'
import {
  MAIN_DIFF_DB_MAX,
  MAIN_DIFF_DB_MIN,
  MAIN_HEATMAP_MAX_SIDE_DEFAULT,
  MAIN_HEATMAP_MAX_SIDE_FRINGES,
  MAIN_INTERF_DB_MAX,
  MAIN_INTERF_DB_MIN,
  MAIN_LEVEL_DB_MAX,
  MAIN_LEVEL_DB_MIN,
  MAIN_NO_INTERF_UNCORRELATED_NOTE,
  buildMainDisplayKey,
  buildMainRequestKey,
  buildMainSeatRequestKey,
  buildMainTargetOptions,
  computeMainDisplayValues,
  computeMainSeatDisplayDb,
  formatBandLabel,
  formatMainTargetValue,
  getMainDiffDisabledReason,
  isSameMainTargetSelection,
  mainFringeResolutionNote,
  mainHeatmapCanvasSize,
  mainHeatmapColor,
  mainHeatmapCssGradient,
  mainHeatmapGridSize,
  mainHeatmapZeroPercent,
  mainInterferenceNote,
  parseHeatmapMode,
  parseMainTargetValue,
  resolveMainTargetRequestFields,
  sanitizeMainMetric,
  sanitizeMainMetricForTarget,
  sanitizeMainTarget,
  sanitizeSpeakerIndex,
  shouldDiscardBaseline,
  withListenerPos,
  withListenerZ,
  type MainHeatmapProjectLike,
} from './mainHeatmap.ts'
import type { render } from '../../wailsjs/go/models'

function baseProject(): MainHeatmapProjectLike {
  return {
    venue: {
      preset: 'arena',
      speakers: [
        { id: 'L', x: -12, y: 0, z: 8, aimYawDeg: -5, aimTiltDeg: -10 },
        { id: 'R', x: 12, y: 0, z: 8, aimYawDeg: 5, aimTiltDeg: -10 },
      ],
    },
    listener: { x: 0, y: 19, z: 1.2, yawDeg: 0 },
    spatial: {
      distanceRolloff: 0.55,
      airAbsorption: 1,
      airCompensation: 0.5,
      airCompensationMaxDb: 9,
      paDirectivity: 'line-array-detailed',
      paHorizDeg: 90,
      paVertDeg: 60,
      arrayElements: 8,
      arrayLengthM: 2.4,
      arraySplayDeg: 4,
    },
  }
}

test('parseHeatmapMode migrates legacy subHeatmap flag cleanly', () => {
  assert.equal(parseHeatmapMode(null, 'on'), 'sub')
  assert.equal(parseHeatmapMode(null, 'off'), 'off')
  assert.equal(parseHeatmapMode(undefined, null), 'off')
  assert.equal(parseHeatmapMode('off', 'on'), 'off')
  assert.equal(parseHeatmapMode('main', 'on'), 'main')
  assert.equal(parseHeatmapMode('sub', 'off'), 'sub')
  assert.equal(parseHeatmapMode('invalid', 'on'), 'sub')
})

test('mainHeatmapColor handles endpoints, clamps, and neutral 0 dB for diverging palettes', () => {
  // level: [-24, +12]
  const lvLow = mainHeatmapColor(MAIN_LEVEL_DB_MIN, 'level')
  const lvHigh = mainHeatmapColor(MAIN_LEVEL_DB_MAX, 'level')
  assert.ok(lvLow[2] > lvLow[0])
  assert.ok(lvHigh[0] > lvHigh[2])
  assert.deepEqual(mainHeatmapColor(-99, 'level'), lvLow)
  assert.deepEqual(mainHeatmapColor(99, 'level'), lvHigh)
  assert.ok(Math.abs(mainHeatmapZeroPercent('level') - (24 / 36) * 100) < 0.01)

  // interference: [-12, +6], neutral at 0 dB (t = 12/18)
  const inLow = mainHeatmapColor(MAIN_INTERF_DB_MIN, 'interference')
  const inZero = mainHeatmapColor(0, 'interference')
  const inHigh = mainHeatmapColor(MAIN_INTERF_DB_MAX, 'interference')
  assert.ok(inLow[2] > inLow[0])
  assert.ok(inHigh[0] > inHigh[2])
  assert.deepEqual(inZero, [196, 202, 212, 175])
  assert.deepEqual(mainHeatmapColor(-100, 'interference'), inLow)
  assert.deepEqual(mainHeatmapColor(100, 'interference'), inHigh)
  assert.ok(Math.abs(mainHeatmapZeroPercent('interference') - (12 / 18) * 100) < 0.01)

  // diff: [-12, +12], neutral at 0 dB (t = 0.5)
  const dfLow = mainHeatmapColor(MAIN_DIFF_DB_MIN, 'diff')
  const dfZero = mainHeatmapColor(0, 'diff')
  const dfHigh = mainHeatmapColor(MAIN_DIFF_DB_MAX, 'diff')
  assert.ok(dfLow[2] > dfLow[0])
  assert.ok(dfHigh[0] > dfHigh[2])
  assert.deepEqual(dfZero, [196, 202, 212, 175])
  assert.deepEqual(mainHeatmapColor(-50, 'diff'), dfLow)
  assert.deepEqual(mainHeatmapColor(50, 'diff'), dfHigh)
  assert.equal(mainHeatmapZeroPercent('diff'), 50)

  assert.ok(mainHeatmapCssGradient('level').startsWith('linear-gradient(90deg,'))
  assert.ok(mainHeatmapCssGradient('interference').startsWith('linear-gradient(90deg,'))
  assert.ok(mainHeatmapCssGradient('diff').startsWith('linear-gradient(90deg,'))
  assert.equal(formatBandLabel(500), '500')
  assert.equal(formatBandLabel(2000), '2k')
})

test('buildMainRequestKey tracks all effective inputs and ignores ineffective ones', () => {
  const p = baseProject()
  const req: render.MainHeatmapRequest = { hz: 2000, cols: 44, rows: 39, speakerIndex: -1, signal: 'uncorrelated' }
  const k0 = buildMainRequestKey(p, req, 80, 70)

  // listener x, y, yawDeg do NOT affect result
  assert.equal(
    buildMainRequestKey({ ...p, listener: { x: 10, y: 50, z: 1.2, yawDeg: 45 } }, req, 80, 70),
    k0,
  )
  // listener z DOES affect result
  assert.notEqual(
    buildMainRequestKey({ ...p, listener: { ...p.listener, z: 2.0 } }, req, 80, 70),
    k0,
  )

  // Speaker position, aim, and ORDER all affect result
  const movedSpk = baseProject()
  movedSpk.venue.speakers[0].x = -10
  assert.notEqual(buildMainRequestKey(movedSpk, req, 80, 70), k0)

  const tiltedSpk = baseProject()
  tiltedSpk.venue.speakers[0].aimTiltDeg = -15
  assert.notEqual(buildMainRequestKey(tiltedSpk, req, 80, 70), k0)

  const reordered = baseProject()
  reordered.venue.speakers = [reordered.venue.speakers[1], reordered.venue.speakers[0]]
  assert.notEqual(buildMainRequestKey(reordered, req, 80, 70), k0)

  // Request fields all affect key
  assert.notEqual(buildMainRequestKey(p, { ...req, hz: 4000 }, 80, 70), k0)
  assert.notEqual(buildMainRequestKey(p, { ...req, cols: 32 }, 80, 70), k0)
  assert.notEqual(buildMainRequestKey(p, { ...req, rows: 30 }, 80, 70), k0)
  assert.notEqual(buildMainRequestKey(p, { ...req, speakerIndex: 0 }, 80, 70), k0)
  assert.notEqual(buildMainRequestKey(p, { ...req, signal: 'identical' }, 80, 70), k0)

  // Spatial fields affect key when active
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, distanceRolloff: 1 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, airAbsorption: 0.5 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, airCompensation: 0.8 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, airCompensationMaxDb: 12 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, paHorizDeg: 110 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, paVertDeg: 40 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, arrayElements: 12 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, arrayLengthM: 3.6 } }, req, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, arraySplayDeg: 10 } }, req, 80, 70), k0)
  // line-array-detailed のときだけ arrayCurve がキーに効く
  assert.notEqual(buildMainRequestKey({ ...p, spatial: { ...p.spatial, arrayCurve: 2.5 } }, req, 80, 70), k0)
  const pSimple = { ...p, spatial: { ...p.spatial, paDirectivity: 'line-array', arrayCurve: 1 } }
  assert.equal(buildMainRequestKey({ ...pSimple, spatial: { ...pSimple.spatial, arrayCurve: 2.5 } }, req, 80, 70), buildMainRequestKey(pSimple, req, 80, 70))
  const pHorn = { ...p, spatial: { ...p.spatial, paDirectivity: 'horn', arrayCurve: 1 } }
  assert.equal(buildMainRequestKey({ ...pHorn, spatial: { ...pHorn.spatial, arrayCurve: 3 } }, req, 80, 70), buildMainRequestKey(pHorn, req, 80, 70))
  const pOmni = { ...p, spatial: { ...p.spatial, paDirectivity: 'omni', arrayCurve: 1 } }
  assert.equal(buildMainRequestKey({ ...pOmni, spatial: { ...pOmni.spatial, arrayCurve: 3 } }, req, 80, 70), buildMainRequestKey(pOmni, req, 80, 70))

  // When airCompensation=0 (or airAbsorption=0), maxDb does NOT affect key
  const compOffA = { ...p, spatial: { ...p.spatial, airCompensation: 0, airCompensationMaxDb: 6 } }
  const compOffB = { ...p, spatial: { ...p.spatial, airCompensation: 0, airCompensationMaxDb: 18 } }
  assert.equal(buildMainRequestKey(compOffA, req, 80, 70), buildMainRequestKey(compOffB, req, 80, 70))

  // When omni, directivity angles & array fields do NOT affect key
  const omniA = { ...p, spatial: { ...p.spatial, paDirectivity: 'omni', paHorizDeg: 60, arrayElements: 4 } }
  const omniB = { ...p, spatial: { ...p.spatial, paDirectivity: 'omni', paHorizDeg: 120, arrayElements: 16 } }
  assert.equal(buildMainRequestKey(omniA, req, 80, 70), buildMainRequestKey(omniB, req, 80, 70))

  // When horn, array fields do NOT affect key, but beam angles DO
  const hornA = { ...p, spatial: { ...p.spatial, paDirectivity: 'horn', paHorizDeg: 90, arrayElements: 4, arrayLengthM: 1 } }
  const hornB = { ...p, spatial: { ...p.spatial, paDirectivity: 'horn', paHorizDeg: 90, arrayElements: 16, arrayLengthM: 5 } }
  const hornC = { ...p, spatial: { ...p.spatial, paDirectivity: 'horn', paHorizDeg: 110, arrayElements: 4, arrayLengthM: 1 } }
  assert.equal(buildMainRequestKey(hornA, req, 80, 70), buildMainRequestKey(hornB, req, 80, 70))
  assert.notEqual(buildMainRequestKey(hornA, req, 80, 70), buildMainRequestKey(hornC, req, 80, 70))

  // Display key includes baseline key & metric
  assert.notEqual(buildMainDisplayKey(k0, '', 'level'), buildMainDisplayKey(k0, 'base1', 'level'))
  assert.notEqual(buildMainDisplayKey(k0, 'base1', 'level'), buildMainDisplayKey(k0, 'base1', 'diff'))
})

test('computeMainDisplayValues computes relative level using baseline RefDb, interference, and diff', () => {
  const cur: render.MainHeatmap = {
    levelDb: [-10, -2, 0, -6],
    interferenceDb: [3, -4, 0, 1],
    refDb: -4,
    cols: 2,
    rows: 2,
    hz: 1000,
  }
  const base: render.MainHeatmap = {
    levelDb: [-8, -5, -2, -6],
    interferenceDb: [0, 0, 0, 0],
    refDb: -6,
    cols: 2,
    rows: 2,
    hz: 1000,
  }
  assert.deepEqual(computeMainDisplayValues(cur, null, 'level'), [-6, 2, 4, -2])
  // With baseline, level uses baseline.refDb (-6) so changes are visible against the fixed reference
  assert.deepEqual(computeMainDisplayValues(cur, base, 'level'), [-4, 4, 6, 0])
  assert.deepEqual(computeMainDisplayValues(cur, base, 'interference'), [3, -4, 0, 1])
  // diff = current - baseline
  assert.deepEqual(computeMainDisplayValues(cur, base, 'diff'), [-2, 3, 2, 0])
  assert.equal(computeMainDisplayValues(cur, null, 'diff'), null)
})

test('baseline discard conditions and speaker/metric sanitization work correctly', () => {
  const base = { presetId: 'arena', resetSeq: 3, speakerCount: 2 }
  assert.equal(shouldDiscardBaseline(null, 'arena', 3), false)
  assert.equal(shouldDiscardBaseline(base, 'arena', 3), false)
  // Preset changed -> discard
  assert.equal(shouldDiscardBaseline(base, 'hall', 3), true)
  // Same preset but project reloaded / re-applied -> discard
  assert.equal(shouldDiscardBaseline(base, 'arena', 4), true)

  // Speaker index sanitization
  assert.equal(sanitizeSpeakerIndex(-1, 2, 2), -1)
  assert.equal(sanitizeSpeakerIndex(1, 2, 2), 1)
  assert.equal(sanitizeSpeakerIndex(2, 2, 2), -1)
  assert.equal(sanitizeSpeakerIndex(2, 3, 2), -1) // missing in baseline
  assert.equal(sanitizeSpeakerIndex(2, 2, 3), -1) // missing in current

  // Metric sanitization
  assert.equal(sanitizeMainMetric('interference', -1, false), 'interference')
  assert.equal(sanitizeMainMetric('interference', 0, false), 'level')
  assert.equal(sanitizeMainMetric('diff', -1, true), 'diff')
  assert.equal(sanitizeMainMetric('diff', -1, false), 'level')
})

test('mainHeatmapGridSize returns odd dimensions with 97 for all+identical and 45 otherwise', () => {
  const venues: Array<[string, number, number]> = [
    ['club', 8, 10],
    ['livehouse', 12, 14],
    ['hall', 30, 40],
    ['arena', 80, 70],
    ['outdoor', 100, 120],
    ['dome', 120, 100],
  ]
  for (const [id, w, d] of venues) {
    const fringes = mainHeatmapGridSize(w, d, -1, 'identical')
    assert.equal(fringes.cols % 2, 1, `${id} fringes cols must be odd`)
    assert.equal(fringes.rows % 2, 1, `${id} fringes rows must be odd`)
    assert.equal(Math.max(fringes.cols, fringes.rows), MAIN_HEATMAP_MAX_SIDE_FRINGES, `${id} fringes max side`)

    for (const [idx, sig] of [
      [-1, 'uncorrelated'],
      [0, 'identical'],
      [0, 'uncorrelated'],
    ] as const) {
      const def = mainHeatmapGridSize(w, d, idx, sig)
      assert.equal(def.cols % 2, 1, `${id} default cols must be odd`)
      assert.equal(def.rows % 2, 1, `${id} default rows must be odd`)
      assert.equal(Math.max(def.cols, def.rows), MAIN_HEATMAP_MAX_SIDE_DEFAULT, `${id} default max side`)
    }

    const canvas = mainHeatmapCanvasSize(fringes.cols, fringes.rows, w, d)
    assert.equal(canvas.cw % 2, 1, `${id} canvas width must be odd`)
    assert.equal(canvas.ch % 2, 1, `${id} canvas height must be odd`)
    assert.ok(canvas.cw >= fringes.cols * 2 && canvas.ch >= fringes.rows * 2, `${id} canvas resolution must match grid`)
  }
})

test('main seat key tracks listener x/y/z and ignores cols/rows while grid key ignores listener x/y', () => {
  const p = baseProject()
  const req: render.MainHeatmapRequest = { hz: 1000, cols: 45, rows: 39, speakerIndex: -1, signal: 'identical' }
  const gridKey0 = buildMainRequestKey(p, req, 80, 70)
  const seatKey0 = buildMainSeatRequestKey(p, req, 80, 70)

  const movedXY = { ...p, listener: { ...p.listener, x: 5.5, y: 22.5 } }
  assert.equal(buildMainRequestKey(movedXY, req, 80, 70), gridKey0)
  assert.notEqual(buildMainSeatRequestKey(movedXY, req, 80, 70), seatKey0)

  const movedZ = { ...p, listener: { ...p.listener, z: 2.0 } }
  assert.notEqual(buildMainRequestKey(movedZ, req, 80, 70), gridKey0)
  assert.notEqual(buildMainSeatRequestKey(movedZ, req, 80, 70), seatKey0)

  const resizedGrid = { ...req, cols: 97, rows: 85 }
  assert.notEqual(buildMainRequestKey(p, resizedGrid, 80, 70), gridKey0)
  assert.equal(buildMainSeatRequestKey(p, resizedGrid, 80, 70), seatKey0)

  // Baseline height / position alignment helpers do not mutate input
  const base = baseProject()
  const alignedZ = withListenerZ(base, 2.5)
  assert.equal(base.listener.z, 1.2)
  assert.equal(alignedZ.listener.z, 2.5)
  assert.equal(alignedZ.listener.x, base.listener.x)
  assert.equal(alignedZ.listener.y, base.listener.y)
  assert.notEqual(
    buildMainRequestKey(alignedZ, req, 80, 70),
    buildMainRequestKey(base, req, 80, 70),
  )

  const alignedPos = withListenerPos(base, { x: 12, y: 34, z: 2.5 })
  assert.equal(base.listener.x, 0)
  assert.equal(base.listener.y, 19)
  assert.equal(base.listener.z, 1.2)
  assert.deepEqual({ x: alignedPos.listener.x, y: alignedPos.listener.y, z: alignedPos.listener.z }, { x: 12, y: 34, z: 2.5 })
  assert.notEqual(
    buildMainSeatRequestKey(alignedPos, req, 80, 70),
    buildMainSeatRequestKey(base, req, 80, 70),
  )
})

test('computeMainSeatDisplayDb supports all metrics without clamping to display range', () => {
  const cur: render.MainSeatLevel = { levelDb: -40.5, interferenceDb: -18.2, refDb: -10.0 }
  const base: render.MainSeatLevel = { levelDb: -20.0, interferenceDb: 3.01, refDb: -12.0 }

  assert.equal(computeMainSeatDisplayDb(cur, null, 'level'), -30.5)
  assert.equal(computeMainSeatDisplayDb(cur, base, 'level'), -28.5)
  assert.equal(computeMainSeatDisplayDb(cur, base, 'interference'), -18.2)
  assert.equal(computeMainSeatDisplayDb(cur, base, 'diff'), -20.5)
  assert.equal(computeMainSeatDisplayDb(cur, null, 'diff'), null)
  assert.equal(computeMainSeatDisplayDb(null, base, 'level'), null)
})

test('mainFringeResolutionNote and mainInterferenceNote match conditions and wording', () => {
  const note = mainFringeResolutionNote(-1, 'identical', 80, 70, 97, 85)
  assert.equal(
    note,
    '細かい縞は格子の間隔(約 0.83 m)より詳しくは表示できません。座席の値は座席の位置で計算しています。',
  )
  const domeNote = mainFringeResolutionNote(-1, 'identical', 120, 100, 97, 81)
  assert.equal(
    domeNote,
    '細かい縞は格子の間隔(約 1.3 m)より詳しくは表示できません。座席の値は座席の位置で計算しています。',
  )
  assert.equal(mainFringeResolutionNote(-1, 'uncorrelated', 80, 70, 45, 39), '')
  assert.equal(mainFringeResolutionNote(0, 'identical', 80, 70, 45, 39), '')

  assert.equal(
    mainInterferenceNote('interference', 'uncorrelated', -1, 2),
    MAIN_NO_INTERF_UNCORRELATED_NOTE,
  )
  assert.equal(
    mainInterferenceNote('interference', 'uncorrelated', -1, 1),
    MAIN_NO_INTERF_UNCORRELATED_NOTE,
  )
  assert.equal(mainInterferenceNote('interference', 'uncorrelated', -1, 3), '')
  assert.equal(mainInterferenceNote('interference', 'identical', -1, 2), '')
  assert.equal(mainInterferenceNote('level', 'uncorrelated', -1, 2), '')
  assert.equal(mainInterferenceNote('interference', 'uncorrelated', 0, 2), '')
})

test('buildMainTargetOptions uses IDs, keeps missing baseline fills selectable, and disables diff appropriately', () => {
  const speakers = [{ id: 'L' }, { id: 'R' }]
  const noFillOpts = buildMainTargetOptions(speakers, [])
  assert.deepEqual(
    noFillOpts.map((o) => [o.value, o.label]),
    [
      ['all', '全台'],
      ['speaker:L', 'L'],
      ['speaker:R', 'R'],
    ],
  )
  assert.equal(formatMainTargetValue({ kind: 'all' }), 'all')
  assert.equal(formatMainTargetValue({ kind: 'speaker', id: 'R' }), 'speaker:R')

  const fills = [{ id: 'FF1' }, { id: 'FF2' }]
  const fillOpts = buildMainTargetOptions(speakers, fills)
  assert.deepEqual(
    fillOpts.map((o) => [o.value, o.label]),
    [
      ['all', '全台+補助'],
      ['main', 'メインだけ'],
      ['fill', '補助だけ'],
      ['speaker:L', 'L'],
      ['speaker:R', 'R'],
      ['fill:FF1', 'FF1'],
      ['fill:FF2', 'FF2'],
    ],
  )
  assert.deepEqual(parseMainTargetValue('all'), { kind: 'all' })
  assert.deepEqual(parseMainTargetValue('-1'), { kind: 'all' })
  assert.deepEqual(parseMainTargetValue('main'), { kind: 'main' })
  assert.deepEqual(parseMainTargetValue('fill'), { kind: 'fill' })
  assert.deepEqual(parseMainTargetValue('speaker:R'), { kind: 'speaker', id: 'R' })
  assert.deepEqual(parseMainTargetValue('fill:FF1'), { kind: 'fillSingle', id: 'FF1' })

  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'all' }, speakers, fills), { target: '', speakerIndex: -1 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'main' }, speakers, fills), { target: 'main', speakerIndex: -1 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'fill' }, speakers, fills), { target: 'fill', speakerIndex: -1 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'fillSingle', id: 'FF2' }, speakers, fills), { target: 'fill', speakerIndex: -1, fillIndex: 1 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'speaker', id: 'R' }, speakers, fills), { target: '', speakerIndex: 1 })

  // FF2 を選んだまま FF1 を消しても、現在と基準でそれぞれ ID から正しい番号を引く(別台比較しない)
  const fillsWithoutFF1 = [{ id: 'FF2' }]
  assert.deepEqual(sanitizeMainTarget({ kind: 'fillSingle', id: 'FF2' }, speakers, fillsWithoutFF1), { kind: 'fillSingle', id: 'FF2' })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'fillSingle', id: 'FF2' }, speakers, fillsWithoutFF1), { target: 'fill', speakerIndex: -1, fillIndex: 0 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'fillSingle', id: 'FF2' }, speakers, fills), { target: 'fill', speakerIndex: -1, fillIndex: 1 })
  assert.equal(resolveMainTargetRequestFields({ kind: 'fillSingle', id: 'FF1' }, speakers, fillsWithoutFF1), null)

  // 選んだ台が現在から消えたら全台に戻す
  assert.deepEqual(sanitizeMainTarget({ kind: 'fillSingle', id: 'FF1' }, speakers, fillsWithoutFF1), { kind: 'all' })
  assert.deepEqual(sanitizeMainTarget({ kind: 'fillSingle', id: 'FF2' }, speakers, []), { kind: 'all' })
  assert.deepEqual(sanitizeMainTarget({ kind: 'main' }, speakers, []), { kind: 'all' })

  // メインの台も同じ: R を選んだまま L を消しても R のまま(index 0 vs 比較元 index 1)
  const speakersWithoutL = [{ id: 'R' }]
  assert.deepEqual(sanitizeMainTarget({ kind: 'speaker', id: 'R' }, speakersWithoutL, []), { kind: 'speaker', id: 'R' })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'speaker', id: 'R' }, speakersWithoutL, []), { target: '', speakerIndex: 0 })
  assert.deepEqual(resolveMainTargetRequestFields({ kind: 'speaker', id: 'R' }, speakers, []), { target: '', speakerIndex: 1 })
  assert.deepEqual(sanitizeMainTarget({ kind: 'speaker', id: 'L' }, speakersWithoutL, []), { kind: 'all' })

  assert.equal(isSameMainTargetSelection({ kind: 'fillSingle', id: 'FF1' }, { kind: 'fillSingle', id: 'FF1' }), true)
  assert.equal(isSameMainTargetSelection({ kind: 'fillSingle', id: 'FF1' }, { kind: 'fillSingle', id: 'FF2' }), false)

  // 比較元に無いフィルも選択自体は維持し、「比較元との差」だけを無効にする
  assert.deepEqual(sanitizeMainTarget({ kind: 'fillSingle', id: 'FF2' }, speakers, fills), { kind: 'fillSingle', id: 'FF2' })
  const baseWithOnlyFF1 = { speakers, fills: [{ id: 'FF1' }], solo: '' }
  assert.equal(getMainDiffDisabledReason({ kind: 'fillSingle', id: 'FF1' }, baseWithOnlyFF1), '')
  assert.notEqual(getMainDiffDisabledReason({ kind: 'fillSingle', id: 'FF2' }, baseWithOnlyFF1), '')
  assert.notEqual(getMainDiffDisabledReason({ kind: 'speaker', id: 'C' }, baseWithOnlyFF1), '')
  assert.equal(sanitizeMainMetricForTarget('diff', { kind: 'fillSingle', id: 'FF2' }, true, true), 'level')
  assert.equal(sanitizeMainMetricForTarget('diff', { kind: 'fillSingle', id: 'FF1' }, true, false), 'diff')

  // 対象「補助だけ」は、比較元にフィルが0台または鳴るフィルが無いとき「比較元との差」を無効にする
  assert.notEqual(getMainDiffDisabledReason({ kind: 'fill' }, { speakers, fills: [] }), '')
  assert.notEqual(getMainDiffDisabledReason({ kind: 'fill' }, { speakers, fills: [{ id: 'FF1', muted: true }] }), '')
  assert.notEqual(getMainDiffDisabledReason({ kind: 'fill' }, { speakers, fills: [{ id: 'FF1', muted: false }], solo: 'main' }), '')
  assert.equal(getMainDiffDisabledReason({ kind: 'fill' }, { speakers, fills: [{ id: 'FF1', muted: true }], solo: 'fill' }), '')
  assert.equal(getMainDiffDisabledReason({ kind: 'fill' }, { speakers, fills: [{ id: 'FF1', muted: false }] }), '')

  assert.equal(sanitizeMainMetricForTarget('interference', { kind: 'fillSingle', id: 'FF1' }, false), 'level')
  assert.equal(sanitizeMainMetricForTarget('interference', { kind: 'fill' }, false), 'interference')
})

test('main heatmap request key includes sub active state and crossover only when mixing mains and audible fills', () => {
  const fillA = { id: 'FF1', x: -2, y: 0, z: 1.4, aimYawDeg: 0, aimTiltDeg: -2, input: 'mono', gainDb: -3, delayMs: 10, lowCutHz: 120, horizDeg: 100, vertDeg: 60, muted: false }
  const fillMuted = { ...fillA, id: 'FF2', muted: true }
  const pNoFill: MainHeatmapProjectLike = {
    ...baseProject(),
    venue: { ...baseProject().venue, subs: [{ id: 'SubL', x: -7, y: 1, z: 0.3 }], fills: [] },
    sub: { enabled: 'off', crossoverHz: 80 },
  }
  const reqAll: render.MainHeatmapRequest = { hz: 500, cols: 45, rows: 39, speakerIndex: -1, signal: 'identical' }
  // フィルが無いときはサブ状態・クロスオーバーをキーに含めない
  assert.equal(
    buildMainRequestKey({ ...pNoFill, sub: { enabled: 'on', crossoverHz: 150 } }, reqAll, 80, 70),
    buildMainRequestKey(pNoFill, reqAll, 80, 70),
  )
  // 鳴るフィルが0台のときも含めない
  const pOnlyMuted: MainHeatmapProjectLike = { ...pNoFill, venue: { ...pNoFill.venue, fills: [fillMuted] } }
  assert.equal(
    buildMainRequestKey({ ...pOnlyMuted, sub: { enabled: 'on', crossoverHz: 150 } }, reqAll, 80, 70),
    buildMainRequestKey(pOnlyMuted, reqAll, 80, 70),
  )
  // メインと鳴るフィルを一緒に足すときだけ含める(分布・座席の両方)
  const pWithFill: MainHeatmapProjectLike = { ...pNoFill, venue: { ...pNoFill.venue, fills: [fillA] } }
  const kOff = buildMainRequestKey(pWithFill, reqAll, 80, 70)
  const sOff = buildMainSeatRequestKey(pWithFill, reqAll, 80, 70)
  const pSubOn80 = { ...pWithFill, sub: { enabled: 'on', crossoverHz: 80 } }
  const pSubOn150 = { ...pWithFill, sub: { enabled: 'on', crossoverHz: 150 } }
  const pSubOnNoSubs = { ...pSubOn80, venue: { ...pSubOn80.venue, subs: [] } }
  assert.notEqual(buildMainRequestKey(pSubOn80, reqAll, 80, 70), kOff)
  assert.notEqual(buildMainSeatRequestKey(pSubOn80, reqAll, 80, 70), sOff)
  assert.notEqual(buildMainRequestKey(pSubOn150, reqAll, 80, 70), buildMainRequestKey(pSubOn80, reqAll, 80, 70))
  assert.notEqual(buildMainSeatRequestKey(pSubOn150, reqAll, 80, 70), buildMainSeatRequestKey(pSubOn80, reqAll, 80, 70))
  assert.notEqual(buildMainRequestKey(pSubOnNoSubs, reqAll, 80, 70), buildMainRequestKey(pSubOn80, reqAll, 80, 70))
  assert.notEqual(buildMainSeatRequestKey(pSubOnNoSubs, reqAll, 80, 70), buildMainSeatRequestKey(pSubOn80, reqAll, 80, 70))
  // クロスオーバーはサブ無効時には効かない
  assert.equal(
    buildMainRequestKey({ ...pWithFill, sub: { enabled: 'off', crossoverHz: 150 } }, reqAll, 80, 70),
    kOff,
  )
  // メインだけ / 補助だけのときはサブ状態を含めない
  const reqMain: render.MainHeatmapRequest = { ...reqAll, target: 'main' }
  const reqFill: render.MainHeatmapRequest = { ...reqAll, target: 'fill' }
  assert.equal(buildMainRequestKey(pSubOn150, reqMain, 80, 70), buildMainRequestKey(pWithFill, reqMain, 80, 70))
  assert.equal(buildMainRequestKey(pSubOn150, reqFill, 80, 70), buildMainRequestKey(pWithFill, reqFill, 80, 70))
})

test('main heatmap request key includes only relevant fills and mute/solo fields', () => {
  const fillA = { id: 'FF1', x: -2, y: 0, z: 1.4, aimYawDeg: 0, aimTiltDeg: -2, input: 'mono', gainDb: -3, delayMs: 10, lowCutHz: 120, horizDeg: 100, vertDeg: 60, muted: false }
  const fillB = { ...fillA, id: 'FF2', x: 2, muted: true }
  const p = {
    ...baseProject(),
    venue: {
      ...baseProject().venue,
      fills: [fillA, fillB],
      mainMuted: false,
      subMuted: false,
      solo: '',
    },
  }
  const reqAll: render.MainHeatmapRequest = { hz: 1000, cols: 45, rows: 39, speakerIndex: -1, signal: 'uncorrelated' }
  const k0 = buildMainRequestKey(p, reqAll, 80, 70)

  // subMuted does NOT affect main/fill direct sound heatmap
  assert.equal(buildMainRequestKey({ ...p, venue: { ...p.venue, subMuted: true } }, reqAll, 80, 70), k0)
  // muted fill changes & fill.id do NOT affect Target=""
  assert.equal(
    buildMainRequestKey({ ...p, venue: { ...p.venue, fills: [{ ...fillA, id: 'FF1x' }, { ...fillB, gainDb: 9, x: 5 }] } }, reqAll, 80, 70),
    k0,
  )
  // audible fill change DOES affect Target=""
  assert.notEqual(
    buildMainRequestKey({ ...p, venue: { ...p.venue, fills: [{ ...fillA, gainDb: 0 }, fillB] } }, reqAll, 80, 70),
    k0,
  )
  // mainMuted and solo DO affect Target=""
  assert.notEqual(buildMainRequestKey({ ...p, venue: { ...p.venue, mainMuted: true } }, reqAll, 80, 70), k0)
  assert.notEqual(buildMainRequestKey({ ...p, venue: { ...p.venue, solo: 'fill' } }, reqAll, 80, 70), k0)

  // Target="main" ignores fills, mainMuted, subMuted, solo
  const reqMain: render.MainHeatmapRequest = { ...reqAll, target: 'main' }
  const km0 = buildMainRequestKey(p, reqMain, 80, 70)
  assert.equal(
    buildMainRequestKey({ ...p, venue: { ...p.venue, mainMuted: true, subMuted: true, solo: 'fill', fills: [{ ...fillA, gainDb: 12 }] } }, reqMain, 80, 70),
    km0,
  )

  // Target="fill" ignores mute/solo and includes all fills
  const reqFill: render.MainHeatmapRequest = { ...reqAll, target: 'fill' }
  const kf0 = buildMainRequestKey(p, reqFill, 80, 70)
  assert.equal(
    buildMainRequestKey({ ...p, venue: { ...p.venue, mainMuted: true, solo: 'main', fills: [fillA, { ...fillB, muted: false }] } }, reqFill, 80, 70),
    kf0,
  )
  assert.notEqual(
    buildMainRequestKey({ ...p, venue: { ...p.venue, fills: [fillA, { ...fillB, delayMs: 25 }] } }, reqFill, 80, 70),
    kf0,
  )

  // Single fillIndex ignores other fills & mute/solo
  const reqSingle: render.MainHeatmapRequest = { ...reqAll, target: 'fill', fillIndex: 0 }
  const ks0 = buildMainRequestKey(p, reqSingle, 80, 70)
  assert.equal(
    buildMainRequestKey({ ...p, venue: { ...p.venue, solo: 'main', fills: [{ ...fillA, muted: true }, { ...fillB, gainDb: 12 }] } }, reqSingle, 80, 70),
    ks0,
  )
  assert.notEqual(
    buildMainRequestKey({ ...p, venue: { ...p.venue, fills: [{ ...fillA, lowCutHz: 200 }, fillB] } }, reqSingle, 80, 70),
    ks0,
  )

  // Seat key also respects target/fill/mute rules
  assert.equal(
    buildMainSeatRequestKey({ ...p, venue: { ...p.venue, subMuted: true } }, reqAll, 80, 70),
    buildMainSeatRequestKey(p, reqAll, 80, 70),
  )
  assert.notEqual(
    buildMainSeatRequestKey({ ...p, venue: { ...p.venue, mainMuted: true } }, reqAll, 80, 70),
    buildMainSeatRequestKey(p, reqAll, 80, 70),
  )
})

test('front/side targets appear only when both kinds exist, and resolve to Go targets', () => {
  const spk = [{ id: 'L' }, { id: 'R' }]
  const ff = { id: 'FF1', kind: 'front' }
  const sl = { id: 'SL', kind: 'side' }
  const values = (fills: { id: string; kind: string }[]) => buildMainTargetOptions(spk, fills).map((o) => o.value)
  assert.deepEqual(values([ff, sl]).slice(0, 5), ['all', 'main', 'fill', 'front', 'side'])
  assert.ok(!values([sl]).includes('side'))

  const sel = parseMainTargetValue('side')
  assert.equal(formatMainTargetValue(sel), 'side')
  assert.deepEqual(resolveMainTargetRequestFields(sel, spk, [ff, sl]), { target: 'side', speakerIndex: -1 })
  assert.deepEqual(sanitizeMainTarget(sel, spk, [ff, sl]), sel)
  const dl = { id: 'DL1', kind: 'delay' }
  assert.deepEqual(values([ff, dl]).slice(0, 5), ['all', 'main', 'fill', 'front', 'delay'])
  const selDelay = parseMainTargetValue('delay')
  assert.deepEqual(resolveMainTargetRequestFields(selDelay, spk, [ff, sl, dl]), { target: 'delay', speakerIndex: -1 })
  assert.deepEqual(sanitizeMainTarget(selDelay, spk, [sl, dl]), selDelay)
  assert.deepEqual(sanitizeMainTarget(selDelay, spk, [dl]), { kind: 'fill' })
  assert.deepEqual(sanitizeMainTarget(sel, spk, [sl]), { kind: 'fill' })
  assert.deepEqual(sanitizeMainTarget(sel, spk, [ff]), { kind: 'all' })
  assert.deepEqual(sanitizeMainTarget(sel, spk, []), { kind: 'all' })
  assert.notEqual(getMainDiffDisabledReason(sel, { speakers: spk, fills: [ff] }), '')
  assert.equal(getMainDiffDisabledReason(sel, { speakers: spk, fills: [ff, sl] }), '')
  assert.notEqual(getMainDiffDisabledReason(sel, { speakers: spk, fills: [ff, sl], solo: 'fill' }), '')
})

test('front/side request keys track only the fills of that kind', () => {
  const ff = { id: 'FF1', kind: 'front', x: 0, y: 0, z: 1.4, gainDb: -3 }
  const sl = { id: 'SL', kind: 'side', x: -15, y: 0, z: 8, gainDb: 3 }
  const p = baseProject()
  const key = (target: string, fills: (typeof ff)[]) =>
    buildMainRequestKey(
      { ...p, venue: { ...p.venue, fills } },
      { hz: 1000, cols: 45, rows: 39, speakerIndex: -1, signal: 'uncorrelated', target },
      80,
      70,
    )
  assert.notEqual(key('side', [ff, { ...sl, gainDb: 5 }]), key('side', [ff, sl]))
  assert.equal(key('side', [{ ...ff, gainDb: 5 }, sl]), key('side', [ff, sl]))
  assert.notEqual(key('front', [{ ...ff, gainDb: 5 }, sl]), key('front', [ff, sl]))
  assert.equal(key('front', [ff, { ...sl, gainDb: 5 }]), key('front', [ff, sl]))
})
