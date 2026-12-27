import test from 'node:test'
import assert from 'node:assert/strict'
import { buildSubPreset } from './subArray.ts'
import {
  PA_RECT_H_UNITS,
  PA_RECT_W_UNITS,
  SUB_HANDLE_H_UNITS,
  SUB_HANDLE_W_UNITS,
  applySubDragPosition,
  computeSubHandleLayouts,
  rectsOverlap,
  startSubDragOffset,
  type Rect,
  type SpeakerLike,
  type ViewBounds,
} from './subHandles.ts'

const STAGE_DEPTH = 6

interface VenueFixture {
  id: string
  widthM: number
  depthM: number
  speakers: SpeakerLike[]
  defaultSubs: { x: number; y: number }[]
}

const VENUES: VenueFixture[] = [
  {
    id: 'club',
    widthM: 8,
    depthM: 10,
    speakers: [
      { x: -2, y: 0, aimYawDeg: -5 },
      { x: 2, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -1.2, y: 1 },
      { x: 1.2, y: 1 },
    ],
  },
  {
    id: 'livehouse',
    widthM: 12,
    depthM: 14,
    speakers: [
      { x: -3, y: 0, aimYawDeg: -5 },
      { x: 3, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -2, y: 1 },
      { x: 2, y: 1 },
    ],
  },
  {
    id: 'hall',
    widthM: 30,
    depthM: 40,
    speakers: [
      { x: -7, y: 0, aimYawDeg: -5 },
      { x: 7, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -4, y: 1 },
      { x: 4, y: 1 },
    ],
  },
  {
    id: 'arena',
    widthM: 80,
    depthM: 70,
    speakers: [
      { x: -12, y: 0, aimYawDeg: -5 },
      { x: 12, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -7, y: 1 },
      { x: 7, y: 1 },
    ],
  },
  {
    id: 'outdoor',
    widthM: 100,
    depthM: 120,
    speakers: [
      { x: -10, y: 0, aimYawDeg: -5 },
      { x: 10, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -6, y: 1 },
      { x: 6, y: 1 },
    ],
  },
  {
    id: 'dome',
    widthM: 120,
    depthM: 100,
    speakers: [
      { x: -18, y: 0, aimYawDeg: -5 },
      { x: 18, y: 0, aimYawDeg: 5 },
    ],
    defaultSubs: [
      { x: -10, y: 1 },
      { x: 10, y: 1 },
    ],
  },
]

function venueView(v: VenueFixture): { unit: number; bounds: ViewBounds } {
  const pad = Math.max(v.widthM, v.depthM) * 0.04
  const minX = -v.widthM / 2 - pad
  const minY = -STAGE_DEPTH - pad
  const w = v.widthM + pad * 2
  const h = v.depthM + STAGE_DEPTH + pad * 2
  return {
    unit: Math.max(w, h) / 60,
    bounds: { minX, maxX: minX + w, minY, maxY: minY + h },
  }
}

function assertNoHandleOverlaps(
  label: string,
  subs: { x: number; y: number }[],
  speakers: SpeakerLike[],
  unit: number,
  bounds: ViewBounds,
) {
  const layouts = computeSubHandleLayouts(subs, speakers, unit, bounds)
  assert.equal(layouts.length, subs.length, label)

  const handleW = SUB_HANDLE_W_UNITS * unit
  const handleH = SUB_HANDLE_H_UNITS * unit
  const paRects: Rect[] = speakers.map((p) => ({
    x: p.x,
    y: p.y,
    w: PA_RECT_W_UNITS * unit,
    h: PA_RECT_H_UNITS * unit,
  }))
  const placed: Rect[] = []

  for (let i = 0; i < layouts.length; i++) {
    const l = layouts[i]
    assert.equal(l.index, i, `${label} index`)
    assert.equal(l.number, i + 1, `${label} number`)
    assert.equal(l.x, subs[i].x, `${label} real x preserved`)
    assert.equal(l.y, subs[i].y, `${label} real y preserved`)

    if (!l.crowded) {
      assert.equal(l.hx, l.x, `${label} uncrowded hx`)
      assert.equal(l.hy, l.y, `${label} uncrowded hy`)
      continue
    }

    const r: Rect = { x: l.hx, y: l.hy, w: handleW, h: handleH }
    assert.ok(r.x - r.w / 2 >= bounds.minX - 1e-6, `${label} #${l.number} left bound`)
    assert.ok(r.x + r.w / 2 <= bounds.maxX + 1e-6, `${label} #${l.number} right bound`)
    assert.ok(r.y - r.h / 2 >= bounds.minY - 1e-6, `${label} #${l.number} top bound`)
    assert.ok(r.y + r.h / 2 <= bounds.maxY + 1e-6, `${label} #${l.number} bottom bound`)

    for (const pa of paRects) {
      assert.equal(rectsOverlap(r, pa), false, `${label} #${l.number} should not overlap PA`)
    }
    for (const prev of placed) {
      assert.equal(rectsOverlap(r, prev), false, `${label} #${l.number} should not overlap another handle`)
    }
    placed.push(r)
  }

  return layouts
}

test('computeSubHandleLayouts leaves separated default subs untouched', () => {
  for (const id of ['club', 'livehouse', 'hall', 'arena', 'dome']) {
    const v = VENUES.find((x) => x.id === id)!
    const { unit, bounds } = venueView(v)
    const layouts = computeSubHandleLayouts(v.defaultSubs, v.speakers, unit, bounds)
    assert.ok(
      layouts.every((l) => !l.crowded && l.hx === l.x && l.hy === l.y),
      `${id} default subs should stay uncrowded`,
    )
  }
})

test('computeSubHandleLayouts keeps club line untouched and separates club lr/cardioid overlapping PA', () => {
  const club = VENUES.find((x) => x.id === 'club')!
  const { unit, bounds } = venueView(club)

  // club の横一列は間隔が十分広く PA とも離れているため従来表示のまま
  const line = buildSubPreset('line', club.widthM, club.depthM)
  const lineLayouts = computeSubHandleLayouts(line.subs, club.speakers, unit, bounds)
  assert.ok(
    lineLayouts.every((l) => !l.crowded && l.hx === l.x && l.hy === l.y),
    'club line should stay uncrowded',
  )

  // club の左右 / カーディオイド前列は PA(±2, 0) と同座標になるため、その台だけずらされる
  const lr = buildSubPreset('lr', club.widthM, club.depthM)
  const lrLayouts = assertNoHandleOverlaps('club lr', lr.subs, club.speakers, unit, bounds)
  assert.ok(lrLayouts.every((l) => l.crowded))

  const cardioid = buildSubPreset('cardioid', club.widthM, club.depthM)
  const cardLayouts = assertNoHandleOverlaps('club cardioid', cardioid.subs, club.speakers, unit, bounds)
  assert.equal(cardLayouts[0].crowded, true)
  assert.equal(cardLayouts[1].crowded, false)
  assert.equal(cardLayouts[2].crowded, true)
  assert.equal(cardLayouts[3].crowded, false)
})

test('computeSubHandleLayouts offsets outdoor default subs overlapping PA', () => {
  const outdoor = VENUES.find((x) => x.id === 'outdoor')!
  const { unit, bounds } = venueView(outdoor)
  const layouts = assertNoHandleOverlaps('outdoor default', outdoor.defaultSubs, outdoor.speakers, unit, bounds)
  assert.ok(layouts.every((l) => l.crowded))
})

test('computeSubHandleLayouts separates cardioid, center, and line presets across large venues', () => {
  for (const id of ['hall', 'arena', 'outdoor', 'dome']) {
    const v = VENUES.find((x) => x.id === id)!
    const { unit, bounds } = venueView(v)
    for (const presetId of ['cardioid', 'center', 'line'] as const) {
      const { subs } = buildSubPreset(presetId, v.widthM, v.depthM)
      const layouts = assertNoHandleOverlaps(`${id} ${presetId}`, subs, v.speakers, unit, bounds)

      if (presetId === 'cardioid') {
        assert.ok(layouts.every((l) => l.crowded), `${id} cardioid should be crowded`)
        // 後列(y=-1.2)は前列(y=0)より上(小さいhy)に配置され、前後が区別しやすい
        assert.ok(layouts[1].hy < layouts[0].hy, `${id} cardioid left rear above front`)
        assert.ok(layouts[3].hy < layouts[2].hy, `${id} cardioid right rear above front`)
      }

      if (presetId === 'center') {
        assert.ok(layouts.every((l) => l.crowded), `${id} center should be crowded`)
        assert.ok(layouts[0].hx < layouts[1].hx, `${id} center keeps left/right order`)
      }

      if (presetId === 'line' && id !== 'hall') {
        assert.ok(layouts.every((l) => l.crowded), `${id} line should be crowded`)
        for (let i = 1; i < layouts.length; i++) {
          assert.ok(layouts[i - 1].hx <= layouts[i].hx + 1e-6, `${id} line keeps left-to-right order`)
        }
      }
    }
  }
})

test('computeSubHandleLayouts handles identical coordinates and stage/wall edges', () => {
  const arena = VENUES.find((x) => x.id === 'arena')!
  const { unit, bounds } = venueView(arena)

  const stacked = Array.from({ length: 8 }, () => ({ x: 0, y: 0 }))
  const stackedLayouts = assertNoHandleOverlaps('stacked 8', stacked, arena.speakers, unit, bounds)
  assert.ok(stackedLayouts.every((l) => l.crowded))

  const corner = [
    { x: -arena.widthM / 2, y: -STAGE_DEPTH },
    { x: -arena.widthM / 2, y: -STAGE_DEPTH },
    { x: -arena.widthM / 2, y: -STAGE_DEPTH + 1 },
  ]
  const cornerLayouts = assertNoHandleOverlaps('corner stacked', corner, arena.speakers, unit, bounds)
  assert.ok(cornerLayouts.every((l) => l.crowded))
})

test('computeSubHandleLayouts handles empty input and invalid unit', () => {
  assert.deepEqual(computeSubHandleLayouts([], [], 1), [])
  const unchanged = computeSubHandleLayouts([{ x: 0, y: 0 }, { x: 0, y: 0 }], [], 0)
  assert.equal(unchanged[0].crowded, false)
  assert.equal(unchanged[1].crowded, false)
})

test('drag offset preserves real world coordinates without jumping', () => {
  const realSub = { x: -10, y: -1.2 }
  const displacedHandle = { x: -10, y: -3.6 }
  // つまみの少し右下を掴んだと想定
  const startPointer = { x: -9.6, y: -3.2 }
  const offset = startSubDragOffset(realSub, startPointer, displacedHandle)

  // ドラッグ開始直後(移動0)で実位置が飛ばない
  const atStart = applySubDragPosition(startPointer, offset)
  assert.ok(Math.abs(atStart.x - realSub.x) < 1e-9)
  assert.ok(Math.abs(atStart.y - realSub.y) < 1e-9)

  // ポインターを (+2.5, +1.0) 動かした分だけ実位置が動く
  const moved = applySubDragPosition({ x: startPointer.x + 2.5, y: startPointer.y + 1.0 }, offset)
  assert.ok(Math.abs(moved.x - (realSub.x + 2.5)) < 1e-9)
  assert.ok(Math.abs(moved.y - (realSub.y + 1.0)) < 1e-9)

  // 表示オフセットも保持される
  assert.ok(Math.abs(offset.displayDx - 0) < 1e-9)
  assert.ok(Math.abs(offset.displayDy - -2.4) < 1e-9)
})
