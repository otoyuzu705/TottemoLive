import test from 'node:test'
import assert from 'node:assert/strict'
import {
  PA_DIRECTIVITY_HORN,
  PA_DIRECTIVITY_LINE_ARRAY,
  PA_DIRECTIVITY_LINE_ARRAY_DETAILED,
  PA_DIRECTIVITY_OMNI,
  computeLineArrayGeometry,
  computeSideInsetLayout,
  effectiveVertBeamDeg,
  elementSideQuad,
  formatReachLines,
  formatReachText,
  intersectRayWithEarPlane,
  isLineArrayDetailed,
  isLineArrayMode,
  isLineArraySingleHorn,
  reachDepthAtPitch,
  speakerBasis,
  paDirectivityDefaultFor,
} from './lineArray.ts'

const EPS = 1e-6

function approx(actual: number, expected: number, eps = EPS, msg?: string) {
  assert.ok(Math.abs(actual - expected) <= eps, `${msg ?? 'approx failed'}: expected ${expected}, got ${actual}`)
}

test('mode helpers distinguish omni, horn, simple and detailed line-array', () => {
  assert.equal(isLineArrayDetailed(PA_DIRECTIVITY_LINE_ARRAY_DETAILED), true)
  assert.equal(isLineArrayDetailed(PA_DIRECTIVITY_LINE_ARRAY), false)
  assert.equal(isLineArrayDetailed(PA_DIRECTIVITY_HORN), false)
  assert.equal(isLineArrayDetailed(PA_DIRECTIVITY_OMNI), false)

  assert.equal(isLineArrayMode(PA_DIRECTIVITY_LINE_ARRAY), true)
  assert.equal(isLineArrayMode(PA_DIRECTIVITY_LINE_ARRAY_DETAILED), true)
  assert.equal(isLineArrayMode(PA_DIRECTIVITY_HORN), false)
  assert.equal(isLineArrayMode(PA_DIRECTIVITY_OMNI), false)

  assert.equal(isLineArraySingleHorn({ arrayElements: 1, arrayLengthM: 2.4 }), true)
  assert.equal(isLineArraySingleHorn({ arrayElements: 8, arrayLengthM: 0 }), true)
  assert.equal(isLineArraySingleHorn({ arrayElements: 8, arrayLengthM: 2.4 }), false)
})

test('effectiveVertBeamDeg keeps simple mode and treats 1-element detailed as horn', () => {
  assert.equal(effectiveVertBeamDeg({ paDirectivity: 'omni', paVertDeg: 60 }), 120)
  assert.equal(effectiveVertBeamDeg({ paDirectivity: 'horn', paVertDeg: 50 }), 50)
  assert.equal(
    effectiveVertBeamDeg({ paDirectivity: 'line-array', paVertDeg: 60, arrayElements: 8, arrayLengthM: 2.4, arraySplayDeg: 4 }),
    11.5,
  )
  assert.equal(
    effectiveVertBeamDeg({ paDirectivity: 'line-array-detailed', paVertDeg: 60, arrayElements: 8, arrayLengthM: 2.4, arraySplayDeg: 4 }),
    11.5,
  )
  // 1素子または全長0ならホーン相当
  assert.equal(
    effectiveVertBeamDeg({ paDirectivity: 'line-array-detailed', paVertDeg: 55, arrayElements: 1, arrayLengthM: 2.4, arraySplayDeg: 10 }),
    55,
  )
  assert.equal(
    effectiveVertBeamDeg({ paDirectivity: 'line-array-detailed', paVertDeg: 55, arrayElements: 8, arrayLengthM: 0, arraySplayDeg: 10 }),
    55,
  )
})

test('speakerBasis matches +y front, +z up, clockwise yaw and pitch tilt', () => {
  const b0 = speakerBasis(0, 0)
  approx(b0.fwd.x, 0)
  approx(b0.fwd.y, 1)
  approx(b0.fwd.z, 0)
  approx(b0.right.x, -1)
  approx(b0.right.y, 0)
  approx(b0.right.z, 0)
  approx(b0.up.x, 0)
  approx(b0.up.y, 0)
  approx(b0.up.z, 1)

  // yaw = +90° (上から見て右回り: +y -> -x)
  const bYaw = speakerBasis(90, 0)
  approx(bYaw.fwd.x, -1)
  approx(bYaw.fwd.y, 0)
  approx(bYaw.fwd.z, 0)
  approx(bYaw.up.z, 1)

  // tilt = -30° (下向き: fwd.z < 0, up.y > 0)
  const bTilt = speakerBasis(0, -30)
  approx(bTilt.fwd.y, Math.cos((30 * Math.PI) / 180))
  approx(bTilt.fwd.z, -0.5)
  approx(bTilt.up.y, 0.5)
  approx(bTilt.up.z, Math.cos((30 * Math.PI) / 180))

  // 単位直交性チェック
  const bMix = speakerBasis(-25, -12)
  const dot = (a: { x: number; y: number; z: number }, b: { x: number; y: number; z: number }) => a.x * b.x + a.y * b.y + a.z * b.z
  approx(dot(bMix.fwd, bMix.fwd), 1)
  approx(dot(bMix.right, bMix.right), 1)
  approx(dot(bMix.up, bMix.up), 1)
  approx(dot(bMix.fwd, bMix.right), 0)
  approx(dot(bMix.fwd, bMix.up), 0)
  approx(dot(bMix.right, bMix.up), 0)
})

test('computeLineArrayGeometry forms a symmetric arc with equal arc-length segments and ends receding backward', () => {
  const g = computeLineArrayGeometry({
    x: -10,
    y: 2,
    z: 8,
    aimYawDeg: 0,
    aimTiltDeg: 0,
    arrayElements: 4,
    arrayLengthM: 2.4,
    arraySplayDeg: 20,
  })
  assert.equal(g.isSingleHorn, false)
  assert.equal(g.isStraight, false)
  assert.equal(g.elementCount, 4)
  approx(g.segmentLengthM, 0.6)
  const expectedR = 2.4 / ((20 * Math.PI) / 180)
  approx(g.radiusM!, expectedR)

  // 区間中点の角度: -7.5°, -2.5°, +2.5°, +7.5°
  const expectedDegs = [-7.5, -2.5, 2.5, 7.5]
  for (let i = 0; i < 4; i++) {
    approx((g.elements[i].angleRad * 180) / Math.PI, expectedDegs[i])
    approx(g.elements[i].arcS, -0.9 + i * 0.6)
  }

  // 上下対称性 & 上下端ほど後退(localFwd < 0)
  const [e0, e1, e2, e3] = g.elements
  approx(e0.localFwd, e3.localFwd)
  approx(e1.localFwd, e2.localFwd)
  approx(e0.localUp, -e3.localUp)
  approx(e1.localUp, -e2.localUp)
  assert.ok(e0.localFwd < e1.localFwd)
  assert.ok(e1.localFwd < 0)

  // ワールド座標(yaw=0, tilt=0 -> localFwd が +y, localUp が +z)
  approx(e0.world.x, -10)
  approx(e0.world.y, 2 + e0.localFwd)
  approx(e0.world.z, 8 + e0.localUp)

  // 弧中央が原点(偶数サンプルなので真ん中の点がちょうど原点)
  const midCurve = g.arcCurve[Math.floor(g.arcCurve.length / 2)]
  approx(midCurve.x, -10)
  approx(midCurve.y, 2)
  approx(midCurve.z, 8)
})

test('computeLineArrayGeometry puts middle element at origin for odd N', () => {
  const g = computeLineArrayGeometry({
    x: 0,
    y: 5,
    z: 7,
    arrayElements: 3,
    arrayLengthM: 1.8,
    arraySplayDeg: 18,
  })
  const mid = g.elements[1]
  approx(mid.arcS, 0)
  approx(mid.angleRad, 0)
  approx(mid.localFwd, 0)
  approx(mid.localUp, 0)
  approx(mid.world.x, 0)
  approx(mid.world.y, 5)
  approx(mid.world.z, 7)
  approx(mid.fwd.y, 1)
  approx(mid.fwd.z, 0)
})

test('computeLineArrayGeometry produces a straight line when splay is 0', () => {
  const g = computeLineArrayGeometry({
    y: 1,
    z: 6,
    arrayElements: 5,
    arrayLengthM: 2.0,
    arraySplayDeg: 0,
  })
  assert.equal(g.isStraight, true)
  assert.equal(g.radiusM, null)
  for (let i = 0; i < 5; i++) {
    approx(g.elements[i].localFwd, 0)
    approx(g.elements[i].angleRad, 0)
    approx(g.elements[i].world.y, 1)
    approx(g.elements[i].world.z, 6 + ((i + 0.5) / 5 - 0.5) * 2.0)
    approx(g.elements[i].fwd.y, 1)
    approx(g.elements[i].fwd.z, 0)
  }
})

test('computeLineArrayGeometry treats 1 element or zero length as single horn at origin', () => {
  const one = computeLineArrayGeometry({
    x: 3,
    y: 4,
    z: 9,
    aimYawDeg: 15,
    aimTiltDeg: -10,
    arrayElements: 1,
    arrayLengthM: 2.4,
    arraySplayDeg: 12,
  })
  assert.equal(one.isSingleHorn, true)
  assert.equal(one.elements.length, 1)
  approx(one.elements[0].world.x, 3)
  approx(one.elements[0].world.y, 4)
  approx(one.elements[0].world.z, 9)
  approx(one.elements[0].angleRad, 0)
  assert.deepEqual(one.arcCurve, [])

  const zeroLen = computeLineArrayGeometry({ arrayElements: 8, arrayLengthM: 0, arraySplayDeg: 10 })
  assert.equal(zeroLen.isSingleHorn, true)
  assert.equal(zeroLen.elements.length, 1)
})

test('computeLineArrayGeometry reflects yaw and tilt in side projection', () => {
  // tilt = -20°: 上端は前(+y)、下端は後ろ(-y)へ傾く
  const tilted = computeLineArrayGeometry({
    y: 0,
    z: 8,
    aimYawDeg: 0,
    aimTiltDeg: -20,
    arrayElements: 4,
    arrayLengthM: 2.0,
    arraySplayDeg: 0,
  })
  assert.ok(tilted.elements[3].world.y > 0)
  assert.ok(tilted.elements[0].world.y < 0)
  assert.ok(tilted.elements[0].fwd.z < 0)

  // yaw = 90°: 側面図(y, z)からは真横向きとなり、前後方向の変位(y)が 0 に縮む
  const sideOn = computeLineArrayGeometry({
    y: 4,
    z: 8,
    aimYawDeg: 90,
    aimTiltDeg: 0,
    arrayElements: 5,
    arrayLengthM: 2.5,
    arraySplayDeg: 30,
  })
  for (const el of sideOn.elements) {
    approx(el.world.y, 4)
    approx(el.fwd.y, 0)
    approx(el.fwd.x, -Math.cos(el.angleRad))
    approx(el.fwd.z, Math.sin(el.angleRad))
  }

  // yaw = 180°: 正面が -y を向き、上下端は +y 側へ後退する
  const rear = computeLineArrayGeometry({
    y: 0,
    z: 8,
    aimYawDeg: 180,
    aimTiltDeg: 0,
    arrayElements: 4,
    arrayLengthM: 2.0,
    arraySplayDeg: 20,
  })
  assert.ok(rear.elements[0].fwd.y < 0)
  assert.ok(rear.elements[0].world.y > 0)
  assert.ok(rear.elements[3].world.y > 0)
})

test('computeSideInsetLayout frames all elements and rays cleanly without NaN', () => {
  const g = computeLineArrayGeometry({
    y: 0,
    z: 8,
    aimYawDeg: 15,
    aimTiltDeg: -10,
    arrayElements: 8,
    arrayLengthM: 2.4,
    arraySplayDeg: 12,
  })
  const layout = computeSideInsetLayout(g, 0, 8)
  assert.ok(layout.viewBox.w > 0 && layout.viewBox.h > 0)
  assert.ok(Number.isFinite(layout.unit) && layout.unit > 0)

  for (const el of g.elements) {
    const quad = elementSideQuad(el.world, el.fwd, el.tangent, layout.boxDepthM, layout.boxHeightM)
    for (const p of quad) {
      assert.ok(p.x >= layout.viewBox.x && p.x <= layout.viewBox.x + layout.viewBox.w)
      assert.ok(p.y >= layout.viewBox.y && p.y <= layout.viewBox.y + layout.viewBox.h)
    }
    const rx = el.world.y + el.fwd.y * layout.rayLenM
    const ry = -(el.world.z + el.fwd.z * layout.rayLenM)
    assert.ok(rx >= layout.viewBox.x && rx <= layout.viewBox.x + layout.viewBox.w)
    assert.ok(ry >= layout.viewBox.y && ry <= layout.viewBox.y + layout.viewBox.h)
  }

  // 1素子ホーン時も正常な viewBox を返す
  const horn = computeLineArrayGeometry({ y: 2, z: 6, aimYawDeg: 180, aimTiltDeg: 0, arrayElements: 1, arrayLengthM: 2.4 })
  const hornLayout = computeSideInsetLayout(horn, 2, 6)
  assert.ok(hornLayout.viewBox.w > 0 && hornLayout.viewBox.h > 0)
  const rx = horn.elements[0].world.y + horn.elements[0].fwd.y * hornLayout.rayLenM
  assert.ok(rx >= hornLayout.viewBox.x && rx <= hornLayout.viewBox.x + hornLayout.viewBox.w)
})

test('computeLineArrayGeometry J-curve matches Go shared expected table (gamma=1,2,3)', () => {
  // Go internal/spatial/array_curve_test.go と同一の期待値表 (n=4, L=2.4, splay=36°, γ=1,2,3)
  const table: readonly [number, number, number, number, number][] = [
    [1, 0, -0.1055391299, -0.8916956064, -0.2356194490],
    [1, 1, -0.0117749178, -0.2996916700, -0.0785398163],
    [1, 2, -0.0117749178, 0.2996916700, 0.0785398163],
    [1, 3, -0.1055391299, 0.8916956064, 0.2356194490],
    [2, 0, 0.0088199740, -0.8960063335, -0.1668971097],
    [2, 1, 0.0342749919, -0.2979373079, 0.0687223393],
    [2, 2, -0.0575525969, 0.2943675174, 0.2258019720],
    [2, 3, -0.2184845524, 0.8722194071, 0.3043417883],
    [3, 0, 0.0848298718, -0.8915858749, -0.1067650628],
    [3, 1, 0.0598666227, -0.2938944838, 0.1607611866],
    [3, 2, -0.0772537848, 0.2898558116, 0.2810252803],
    [3, 3, -0.2556399703, 0.8626977897, 0.3129320807],
  ]
  for (const [gamma, i, pf, pu, alphaRad] of table) {
    const g = computeLineArrayGeometry({
      arrayElements: 4,
      arrayLengthM: 2.4,
      arraySplayDeg: 36,
      arrayCurve: gamma,
    })
    const el = g.elements[i]
    approx(el.localFwd, pf, 1e-9, `gamma=${gamma} i=${i} pf`)
    approx(el.localUp, pu, 1e-9, `gamma=${gamma} i=${i} pu`)
    approx(el.angleRad, alphaRad, 1e-9, `gamma=${gamma} i=${i} alphaRad`)
  }
})

test('intersectRayWithEarPlane and reach formatting handle hits, overshoot, and upward rays', () => {
  // 下向きで客席内に当たる: z=8 -> 1.2 (dz=-6.8), tilt=-45° -> y=6.8
  const s45 = Math.sin(Math.PI / 4)
  const hit = intersectRayWithEarPlane(
    { x: 0, y: 0, z: 8 },
    { x: 0, y: s45, z: -s45 },
    1.2,
    70,
    75,
  )
  assert.equal(hit.hitInAudience, true)
  approx(hit.hitY!, 6.8, 1e-6)
  approx(hit.endY, 6.8, 1e-6)
  approx(hit.endZ, 1.2, 1e-6)

  // 浅い角度で客席(70m)を超える: 印を付けず端で切る
  const s5 = Math.sin((5 * Math.PI) / 180)
  const c5 = Math.cos((5 * Math.PI) / 180)
  const over = intersectRayWithEarPlane(
    { x: 0, y: 0, z: 8 },
    { x: 0, y: c5, z: -s5 },
    1.2,
    70,
    75,
  )
  assert.equal(over.hitInAudience, false)
  assert.equal(over.hitY, null)
  approx(over.endY, 75, 1e-6)

  // 上向き: 印を付けない
  const up = intersectRayWithEarPlane(
    { x: 0, y: 0, z: 8 },
    { x: 0, y: c5, z: s5 },
    1.2,
    70,
    75,
  )
  assert.equal(up.hitInAudience, false)
  assert.equal(up.hitY, null)
  assert.ok(up.endZ > 8)

  // reachDepthAtPitch と formatReachText
  const r = reachDepthAtPitch(0, 8, -45, 1.2)
  approx(r!, 6.8, 1e-6)
  assert.equal(reachDepthAtPitch(0, 8, 2, 1.2), null)
  const g = computeLineArrayGeometry({
    y: 0,
    z: 8,
    aimTiltDeg: -23,
    arrayElements: 8,
    arrayLengthM: 2.4,
    arraySplayDeg: 34,
    arrayCurve: 2.5,
  })
  approx(g.topPitchDeg, -6, 1e-6)
  approx(g.bottomPitchDeg, -40, 1e-6)
  const txt = formatReachText(g, 1.2, 70)
  assert.ok(txt.includes('上端 −6°') && txt.includes('下端 −40°'), `unexpected reach text: ${txt}`)

  // 客席の奥行きを超える上端・水平/上向きの上端は「最後列の先」と表示し、2行で返す
  const overLines = formatReachLines(
    {
      topEnd: { x: 0, y: 0, z: 8 },
      topPitchDeg: -3, // 6.8 / tan(3°) ≒ 129.8 m > 70 m
      bottomEnd: { x: 0, y: 0, z: 8 },
      bottomPitchDeg: -45, // 6.8 m
    },
    1.2,
    70,
  )
  assert.equal(overLines.top, '上端 −3° → 最後列の先')
  assert.equal(overLines.bottom, '下端 −45° → 7 m')

  const upLines = formatReachLines(
    {
      topEnd: { x: 0, y: 0, z: 8 },
      topPitchDeg: 2,
      bottomEnd: { x: 0, y: 0, z: 8 },
      bottomPitchDeg: -20,
    },
    1.2,
    70,
  )
  assert.equal(upLines.top, '上端 +2° → 最後列の先')
  assert.ok(upLines.bottom.startsWith('下端 −20° → '))
})

test('PAの種類の既定は、傾きが会場の標準から大きく外れていたら無指向にする', () => {
  const std = [{ aimTiltDeg: -28 }, { aimTiltDeg: -28 }]
  const d = 'line-array-detailed'
  assert.equal(paDirectivityDefaultFor(d, std, std), d)
  assert.equal(paDirectivityDefaultFor(d, std, [{ aimTiltDeg: -24 }, { aimTiltDeg: -28 }]), d)
  assert.equal(paDirectivityDefaultFor(d, std, [{ aimTiltDeg: -8 }, { aimTiltDeg: -8 }]), 'omni')
  assert.equal(paDirectivityDefaultFor('omni', [{ aimTiltDeg: -5 }], [{ aimTiltDeg: -30 }]), 'omni')
})
