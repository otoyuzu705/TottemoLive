import test from 'node:test'
import assert from 'node:assert/strict'
import {
  applyDragShift,
  computeDragShift,
  consumeAppliedBaselineHandoff,
  resolveSuggestViewAction,
  updateSuggestSnapshotMode,
  type AppliedBaselinePayload,
  type MainBaselineSnapshot,
  type SuggestViewStateInput,
} from './suggestHandoff.ts'
import type { project } from '../../wailsjs/go/models'

function dummyProj(preset = 'arena', speakerCount = 2): project.Project {
  return {
    venue: {
      preset,
      speakers: Array.from({ length: speakerCount }, (_, i) => ({
        id: `S${i}`,
        x: i === 0 ? -10 : 10,
        y: 0,
        z: 8,
        aimYawDeg: 0,
        aimTiltDeg: -10,
      })),
    },
  } as unknown as project.Project
}

test('consumeAppliedBaselineHandoff consumes payload once and clears it', () => {
  const payload: AppliedBaselinePayload = {
    seq: 1,
    proj: dummyProj('arena', 2),
    presetId: 'arena',
    resetSeq: 3,
  }
  const first = consumeAppliedBaselineHandoff(payload)
  assert.deepEqual(first.consumed, payload)
  assert.equal(first.nextApplied, null)

  const second = consumeAppliedBaselineHandoff(first.nextApplied)
  assert.equal(second.consumed, null)
  assert.equal(second.nextApplied, null)
})

test('applied baseline is not re-processed after remount', () => {
  const payload: AppliedBaselinePayload = {
    seq: 1,
    proj: dummyProj('arena', 2),
    presetId: 'arena',
    resetSeq: 3,
  }
  const emptyView: SuggestViewStateInput = {
    mode: 'off',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  }

  // First mount consumes appliedBaseline and applies it
  const { consumed, nextApplied } = consumeAppliedBaselineHandoff(payload)
  const firstAction = resolveSuggestViewAction(consumed, false, null, emptyView)
  assert.equal(firstAction.type, 'apply')
  if (firstAction.type === 'apply') {
    assert.equal(firstAction.targetMode, 'main')
    assert.equal(firstAction.clearSavedSnapshot, true)
    assert.equal(firstAction.baseline.meta.presetId, 'arena')
    assert.equal(firstAction.baseline.meta.resetSeq, 3)
    assert.equal(firstAction.baseline.meta.speakerCount, 2)
  }

  // User clears baseline and switches mode, then remounts VenueMap (e.g. from Spectrum tab)
  const remountAction = resolveSuggestViewAction(nextApplied, false, null, emptyView)
  assert.deepEqual(remountAction, { type: 'none' })
})

test('remount during suggestion preview preserves saved state and restores on exit', () => {
  const origBaseline: MainBaselineSnapshot = {
    meta: { presetId: 'hall', resetSeq: 2, speakerCount: 2 },
    proj: dummyProj('hall', 2),
  }
  const beforeEnter: SuggestViewStateInput = {
    mode: 'sub',
    baseline: origBaseline,
    baselineRaw: { reqKey: 'base-k', res: { cols: 1, rows: 1, hz: 1000, levelDb: [0], interferenceDb: [0], refDb: 0 } },
    seatBaselineRaw: { reqKey: 'seat-k', res: { levelDb: 0, interferenceDb: 0, refDb: 0 } },
    metric: 'diff',
  }

  // Enter suggestion preview
  const enterAction = resolveSuggestViewAction(null, true, null, beforeEnter)
  assert.equal(enterAction.type, 'enter')
  assert.equal(enterAction.targetMode, 'main')
  const saved = enterAction.savedSnapshot
  assert.equal(saved.mode, 'sub')
  assert.equal(saved.userChangedMode, false)
  assert.deepEqual(saved.baseline, origBaseline)
  assert.equal(saved.metric, 'diff')

  // Remount VenueMap while suggestion is still active (local state was reset)
  const remountLocal: SuggestViewStateInput = {
    mode: 'sub',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  }
  const remountAction = resolveSuggestViewAction(null, true, saved, remountLocal)
  assert.deepEqual(remountAction, { type: 'remount', targetMode: 'main' })

  // Exit suggestion preview -> restores original snapshot completely
  const exitAction = resolveSuggestViewAction(null, false, saved, {
    mode: 'main',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  })
  assert.equal(exitAction.type, 'exit')
  if (exitAction.type === 'exit') {
    assert.equal(exitAction.clearSavedSnapshot, true)
    assert.equal(exitAction.restored.mode, 'sub')
    assert.deepEqual(exitAction.restored.baseline, origBaseline)
    assert.equal(exitAction.restored.baselineRaw?.reqKey, 'base-k')
    assert.equal(exitAction.restored.seatBaselineRaw?.reqKey, 'seat-k')
    assert.equal(exitAction.restored.metric, 'diff')
  }
})

test('user changing heatmap mode during suggestion preview keeps that mode across remount and exit', () => {
  const beforeEnter: SuggestViewStateInput = {
    mode: 'off',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  }
  const enterAction = resolveSuggestViewAction(null, true, null, beforeEnter)
  assert.equal(enterAction.type, 'enter')
  const updated = updateSuggestSnapshotMode(enterAction.savedSnapshot, 'sub')
  assert.ok(updated)
  assert.equal(updated.mode, 'sub')
  assert.equal(updated.userChangedMode, true)

  // Remount during suggestion preview keeps user-selected 'sub' instead of forcing 'main'
  const remountAction = resolveSuggestViewAction(null, true, updated, {
    mode: 'sub',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  })
  assert.deepEqual(remountAction, { type: 'remount', targetMode: 'sub' })

  // Exit preserves user-selected 'sub'
  const exitAction = resolveSuggestViewAction(null, false, updated, {
    mode: 'sub',
    baseline: null,
    baselineRaw: null,
    seatBaselineRaw: null,
    metric: 'level',
  })
  assert.equal(exitAction.type, 'exit')
  if (exitAction.type === 'exit') {
    assert.equal(exitAction.restored.mode, 'sub')
  }

  // Null snapshot remains null
  assert.equal(updateSuggestSnapshotMode(null, 'main'), null)
})

test('computeDragShift and applyDragShift prevent jump after layout shift', () => {
  // No layout shift
  const zeroShift = computeDragShift({ x: 10, y: 20 }, { x: 10, y: 20 })
  assert.deepEqual(zeroShift, { x: 0, y: 0 })
  assert.deepEqual(applyDragShift({ x: 12, y: 25 }, zeroShift), { x: 12, y: 25 })

  // Layout shifted SVG upward so same clientY maps to y=26 instead of y=20
  const shift = computeDragShift({ x: 10, y: 20 }, { x: 10, y: 26 })
  assert.deepEqual(shift, { x: 0, y: 6 })
  // First move with 0 pointer delta stays at (10, 20)
  assert.deepEqual(applyDragShift({ x: 10, y: 26 }, shift), { x: 10, y: 20 })
  // Move +1.5 m in X, -2.0 m in Y moves cleanly from (10, 20) to (11.5, 18)
  assert.deepEqual(applyDragShift({ x: 11.5, y: 24 }, shift), { x: 11.5, y: 18 })
})
