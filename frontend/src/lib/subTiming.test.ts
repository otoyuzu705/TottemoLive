import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildSubTimingKey,
  formatAlignResultNotice,
  formatCappedNotice,
  formatCurrentCancelledNotice,
  formatDeg1,
  formatDropDb,
  formatMs2,
  formatPairDiffWarning,
  formatPhaseDriftNotice,
  guardedReasonLabel,
  type SubTimingInput,
} from './subTiming.ts'

function baseTiming(overrides: Partial<SubTimingInput> = {}): SubTimingInput {
  return {
    units: [],
    pairs: [],
    crossoverHz: 90,
    phaseDiffDeg: 0,
    dropDb: 0,
    commonDelayMs: 2.5,
    proposedCommonMs: 4.1,
    capped: false,
    guarded: '',
    currentCancelled: false,
    ...overrides,
  }
}

test('buildSubTimingKey tracks timing-relevant fields and ignores unrelated changes', () => {
  const p = {
    venue: {
      preset: 'arena',
      speakers: [{ x: -12, y: 0, z: 8 }],
      subs: [{ id: 'F', x: -10, y: 0, z: 0.5, subDelayMs: 2, subPolarity: 'normal', subGainDb: 0 }],
    },
    sub: { enabled: 'on', model: 'physical', alignment: 'manual', crossoverHz: 90 },
    spatial: { distanceRolloff: 0.55 },
    listener: { x: 0, y: 19, z: 1.2 },
  }
  const k0 = buildSubTimingKey(p)
  assert.ok(k0.length > 0)
  assert.equal(buildSubTimingKey(null), '')

  // Unrelated: listener & sub.enabled
  const withListener = {
    ...p,
    listener: { x: 10, y: 40, z: 2 },
    sub: { ...p.sub, enabled: 'off' },
  }
  assert.equal(buildSubTimingKey(withListener), k0)

  // Relevant: preset, speakers, subs, crossover, alignment, model, rolloff
  assert.notEqual(buildSubTimingKey({ ...p, venue: { ...p.venue, preset: 'dome' } }), k0)
  assert.notEqual(buildSubTimingKey({ ...p, venue: { ...p.venue, speakers: [{ x: -10, y: -2, z: 8 }] } }), k0)
  assert.notEqual(
    buildSubTimingKey({
      ...p,
      venue: { ...p.venue, subs: [{ ...p.venue.subs[0], subDelayMs: 3.5 }] },
    }),
    k0,
  )
  assert.notEqual(buildSubTimingKey({ ...p, sub: { ...p.sub, crossoverHz: 80 } }), k0)
  assert.notEqual(buildSubTimingKey({ ...p, sub: { ...p.sub, alignment: 'foh' } }), k0)
  assert.notEqual(buildSubTimingKey({ ...p, sub: { ...p.sub, model: 'classic' } }), k0)
  assert.notEqual(buildSubTimingKey({ ...p, spatial: { distanceRolloff: 1.0 } }), k0)
})

test('formatPairDiffWarning warns on >= 0.1 ms delta and selects worst pair', () => {
  // No pairs
  assert.equal(formatPairDiffWarning(baseTiming(), 'manual'), null)

  // Small delta (< 0.1 ms)
  const small = baseTiming({
    pairs: [{ frontId: 'F', rearId: 'R', spacingMs: 3.5, configuredDiffMs: 3.5, effectiveDiffMs: 3.5, fohDiffMs: 3.45 }],
  })
  assert.equal(formatPairDiffWarning(small, 'manual'), null)
  assert.equal(formatPairDiffWarning(small, 'foh'), null)

  // Large delta: manual preview warning vs foh active warning
  const large = baseTiming({
    pairs: [
      { frontId: 'F1', rearId: 'R1', spacingMs: 3.5, configuredDiffMs: 3.5, effectiveDiffMs: 3.5, fohDiffMs: 3.2 },
      { frontId: 'F2', rearId: 'R2', spacingMs: 3.5, configuredDiffMs: 3.5, effectiveDiffMs: 0.13, fohDiffMs: 0.13 },
    ],
  })
  const wManual = formatPairDiffWarning(large, 'manual')
  assert.ok(wManual)
  assert.equal(wManual.frontId, 'F2')
  assert.equal(wManual.showAlignButton, false)
  assert.equal(wManual.text, '自動(FOH)に切り替えると前後差が 3.50 → 0.13 ms に変わります')

  const wFoh = formatPairDiffWarning(large, 'foh')
  assert.ok(wFoh)
  assert.equal(wFoh.showAlignButton, true)
  assert.equal(wFoh.text, '自動(FOH)のため前後差が 3.50 → 0.13 ms になっています')
})

test('formatPhaseDriftNotice, formatCappedNotice, guardedReasonLabel, and formatAlignResultNotice', () => {
  assert.equal(formatPhaseDriftNotice(baseTiming({ dropDb: 0.39 }), 'manual'), '')
  assert.equal(formatPhaseDriftNotice(baseTiming({ dropDb: 1.5 }), 'foh'), '')
  assert.equal(formatPhaseDriftNotice(baseTiming({ dropDb: 1.5, guarded: 'cancelled' }), 'manual'), '')
  assert.equal(formatPhaseDriftNotice(baseTiming({ dropDb: 1.5, currentCancelled: true }), 'manual'), '')
  assert.equal(
    formatPhaseDriftNotice(baseTiming({ dropDb: 0.4, commonDelayMs: 1.2, proposedCommonMs: 4.56 }), 'manual'),
    'クロスオーバーでメインとサブの位相がずれています。再計算すると共通遅延が 1.20 → 4.56 ms になります',
  )
  assert.equal(
    formatPhaseDriftNotice(baseTiming({ dropDb: 0.8, commonDelayMs: 50, proposedCommonMs: 50 }), 'manual'),
    'クロスオーバーで位相がずれていますが、共通遅延の調整では改善できません。',
  )
  assert.equal(
    formatPhaseDriftNotice(baseTiming({ dropDb: 0.8, commonDelayMs: 1.231, proposedCommonMs: 1.234 }), 'manual'),
    'クロスオーバーで位相がずれていますが、共通遅延の調整では改善できません。',
  )

  assert.equal(formatCurrentCancelledNotice(baseTiming({ currentCancelled: false })), '')
  assert.equal(
    formatCurrentCancelledNotice(baseTiming({ currentCancelled: true, guarded: '' })),
    '現在の設定では基準点(FOH)で信号が打ち消し合っています。共通遅延の再計算で改善できます。',
  )
  assert.equal(formatCurrentCancelledNotice(baseTiming({ currentCancelled: true, guarded: 'cancelled' })), '')

  assert.equal(formatCappedNotice(baseTiming({ capped: false })), '')
  assert.equal(formatCappedNotice(baseTiming({ capped: true, guarded: 'cancelled' })), '')
  assert.equal(
    formatCappedNotice(baseTiming({ capped: true })),
    '共通遅延が 50 ms の上限に当たるため、再計算しても位相を合わせきれないことがあります。',
  )

  assert.ok(guardedReasonLabel('no-mains').includes('メインPA'))
  assert.ok(guardedReasonLabel('no-subs').includes('サブウーファー'))
  assert.ok(guardedReasonLabel('cancelled').includes('打ち消し'))
  assert.equal(guardedReasonLabel(''), '')

  assert.equal(
    formatAlignResultNotice(baseTiming({ commonDelayMs: 2.34, capped: true }), {
      prefix: 'カーディオイド配置を適用しました',
      rearDelayMs: 3.5,
    }),
    'カーディオイド配置を適用しました（共通遅延 2.34 ms・50ms上限・前後差 3.50 ms・後列反転・手動）',
  )
  assert.equal(
    formatAlignResultNotice(baseTiming({ guarded: 'no-mains' }), { prefix: '共通遅延を再計算しました' }),
    '変更していません: メインPAがないため共通遅延を計算できません。',
  )
  assert.equal(
    formatAlignResultNotice(baseTiming({ guarded: 'cancelled' }), { prefix: '前後差を保つ整合に切り替えました' }),
    '変更していません: 基準点(FOH)で信号が打ち消し合うため共通遅延を計算できません。',
  )

  assert.equal(formatMs2(3.5), '3.50')
  assert.equal(formatDeg1(12.34), '+12.3°')
  assert.equal(formatDeg1(-5), '-5.0°')
  assert.equal(formatDropDb(0.321), '0.32 dB')
})
