import type { GameMovement } from '@/features/games/types'

export const WIDTH = 720
export const HEIGHT = 900
export const ORIGIN = { x: 360, y: 846 }
export const BASE_MAX_SCORE = 8000
export const MAX_SCORE = BASE_MAX_SCORE + 999
export const DIRECT_BONUS = 40
export const GOLD_BONUS = 200
export const WARNING_SECONDS = 3
export const TICK = 20
export const BALL_RADIUS = 10
export const MAX_AIM = 960
const UNITS = 200

export type Point = { x: number; y: number }
export type HiddenStar = Point & { points: number }
type Constellation = {
  center: Point
  stars: Point[]
  goldStar?: number
  spin?: number
  driftX?: number
}
export type Stage = {
  endMs: number
  limitMs?: number
  value: number
  bonus: number
  directBonus?: number
  groups: Constellation[]
  portals: Point[]
  hiddenStars?: HiddenStar[]
}
export type StarMap = { stages: Stage[] }
export type GameEffect = Point & {
  kind:
    | 'launch'
    | 'bounce'
    | 'gate'
    | 'star'
    | 'gold'
    | 'chain'
    | 'blast'
    | 'stage'
  at: number
  level: number
  points: number
}

function within(point: Point, center: Point, radius: number): boolean {
  const dx = point.x * UNITS - center.x
  const dy = point.y * UNITS - center.y
  return dx * dx + dy * dy <= radius * radius * UNITS * UNITS
}

export function direction(aim: number): Point {
  return { x: aim, y: -Math.round(Math.sqrt(1_000_000 - aim * aim)) }
}

export function aimAt(point: Point): number {
  const dx = point.x - ORIGIN.x
  const distance = Math.hypot(dx, Math.max(1, ORIGIN.y - point.y))
  return Math.max(
    -MAX_AIM,
    Math.min(MAX_AIM, Math.round((dx * 1000) / distance))
  )
}

export class PinballGame {
  readonly map: StarMap
  stage: Stage
  readonly movements: GameMovement[] = []
  readonly effects: GameEffect[] = []
  readonly lit = new Uint8Array(6)
  elapsed = 0
  stageIndex = 0
  stageStartedAt = 0
  hits = 0
  readyAt = 0
  explodeAt = 0
  cleared = 0
  private chain = 0
  private completed = 0
  private visibleScore = 0
  private hiddenScore = 0
  private readonly hiddenLit: number[] = []
  private insideGate = false
  private position = { x: 0, y: 0 }
  private previous = { x: 0, y: 0 }
  private velocity = { x: 0, y: 0 }

  constructor(map: StarMap) {
    this.map = map
    this.stage = structuredClone(map.stages[0])
  }

  get finished(): boolean {
    return this.stageIndex === this.map.stages.length
  }

  get score(): number {
    return this.visibleScore + this.hiddenScore
  }

  get stageEndMs(): number {
    return this.stage.limitMs
      ? this.stageStartedAt + this.stage.limitMs
      : this.stage.endMs
  }

  get secondsLeft(): number {
    if (this.finished) return 0
    return Math.ceil((this.stageEndMs - this.elapsed) / 1000)
  }

  get radius(): number {
    return [48, 72, 100][Math.min(this.hits, 2)]
  }

  ball(alpha = 1): Point {
    return {
      x:
        (this.previous.x + (this.position.x - this.previous.x) * alpha) / UNITS,
      y:
        (this.previous.y + (this.position.y - this.previous.y) * alpha) / UNITS,
    }
  }

  act(input: Point): boolean {
    if (this.finished || this.movements.at(-1)?.elapsed_ms === this.elapsed) {
      return false
    }
    if (this.explodeAt) {
      if (input.x !== 0 || input.y !== 0) return false
      this.explode()
      this.checkStage()
    } else {
      if (
        this.elapsed < this.readyAt ||
        !Number.isInteger(input.x) ||
        Math.abs(input.x) > MAX_AIM ||
        input.y !== direction(input.x).y
      ) {
        return false
      }
      this.position = { x: ORIGIN.x * UNITS, y: ORIGIN.y * UNITS }
      this.previous = { ...this.position }
      this.velocity = { x: input.x, y: input.y }
      this.explodeAt = Math.min(this.elapsed + 2400, this.stageEndMs)
      this.insideGate = false
      this.hits = 0
      this.chain = 0
      this.emit('launch', ORIGIN)
    }
    this.movements.push({ elapsed_ms: this.elapsed, x: input.x, y: input.y })
    return true
  }

  resume(history: GameMovement[], until: number): void {
    for (const move of history) {
      if (
        !move ||
        !Number.isInteger(move.elapsed_ms) ||
        move.elapsed_ms < this.elapsed ||
        move.elapsed_ms > until ||
        move.elapsed_ms % TICK !== 0
      ) {
        break
      }
      this.advance(move.elapsed_ms)
      if (!this.act(move)) break
    }
    this.advance(until)
    this.effects.length = 0
  }

  advance(until: number): void {
    while (!this.finished && this.elapsed + TICK <= until) {
      const stage = this.stage
      this.elapsed += TICK
      this.moveConstellations()
      if (this.explodeAt) {
        this.previous.x = this.position.x
        this.previous.y = this.position.y
        for (
          let step = 0;
          step < 4 && this.explodeAt && this.cleared < stage.groups.length;
          step++
        ) {
          this.fly(stage)
        }
        if (this.explodeAt && this.elapsed >= this.explodeAt) {
          this.explode()
        }
      }
      this.checkStage()
    }
  }

  private moveConstellations(): void {
    const initial = this.map.stages[this.stageIndex].groups
    const elapsed = this.elapsed - this.stageStartedAt
    const scale = 10_000
    for (let index = 0; index < this.stage.groups.length; index++) {
      const group = this.stage.groups[index]
      if (!group.spin) continue
      const base = initial[index]
      const angle = (group.spin * elapsed * Math.PI) / 180_000
      const sine = Math.round(Math.sin(angle) * scale)
      const cosine = Math.round(Math.cos(angle) * scale)
      group.center.x =
        base.center.x + Math.trunc(((group.driftX ?? 0) * sine) / scale)
      for (let star = 0; star < group.stars.length; star++) {
        const dx = base.stars[star].x - base.center.x
        const dy = base.stars[star].y - base.center.y
        group.stars[star].x =
          group.center.x + Math.trunc((dx * cosine - dy * sine) / scale)
        group.stars[star].y =
          group.center.y + Math.trunc((dx * sine + dy * cosine) / scale)
      }
    }
  }

  private emit(
    kind: GameEffect['kind'],
    point: Point,
    level = 0,
    points = 0,
    delay = 0
  ): void {
    this.effects.push({
      kind,
      x: point.x,
      y: point.y,
      at: this.elapsed + delay,
      level,
      points,
    })
  }

  private checkStage(): void {
    if (
      this.cleared < this.stage.groups.length &&
      this.elapsed < this.stageEndMs
    ) {
      return
    }
    if (this.explodeAt) this.retireBall()
    this.stageIndex++
    if (!this.finished) {
      this.stage = structuredClone(this.map.stages[this.stageIndex])
      this.stageStartedAt = this.elapsed
      this.completed = 0
      this.lit.fill(0)
      this.cleared = 0
      this.emit('stage', { x: WIDTH / 2, y: HEIGHT / 2 }, this.stageIndex)
    }
  }

  private retireBall(): void {
    this.explodeAt = 0
    this.readyAt = this.elapsed + 200
  }

  private explode(): void {
    this.emit('blast', this.ball(), this.radius)
    this.illuminate(this.position, this.radius, false)
    this.retireBall()
  }

  private fly(stage: Stage): void {
    const { position, velocity } = this
    position.x += velocity.x
    position.y += velocity.y
    if (
      position.x < BALL_RADIUS * UNITS ||
      position.x > (WIDTH - BALL_RADIUS) * UNITS
    ) {
      const wall =
        position.x < BALL_RADIUS * UNITS ? BALL_RADIUS : WIDTH - BALL_RADIUS
      position.x = 2 * wall * UNITS - position.x
      velocity.x = -velocity.x
      this.emit('bounce', this.ball())
    }
    if (position.y < BALL_RADIUS * UNITS) {
      position.y = 2 * BALL_RADIUS * UNITS - position.y
      velocity.y = -velocity.y
      this.emit('bounce', this.ball())
    }
    if (position.y > (HEIGHT + BALL_RADIUS) * UNITS) {
      this.retireBall()
      return
    }
    let inside = false
    for (let index = 0; index < stage.portals.length; index++) {
      const portal = stage.portals[index]
      if (!within(portal, position, 29)) continue
      inside = true
      if (!this.insideGate) {
        const exit = stage.portals[index ^ 1]
        this.emit('gate', portal, index >> 1)
        position.x = exit.x * UNITS
        position.y = exit.y * UNITS
        this.previous.x = position.x
        this.previous.y = position.y
        this.emit('gate', exit, index >> 1)
      }
      break
    }
    this.insideGate = inside
    this.illuminate(position, 25, true)
  }

  private award(points: number): number {
    const earned = Math.min(points, BASE_MAX_SCORE - this.visibleScore)
    this.visibleScore += earned
    return earned
  }

  private illuminate(
    center: Point,
    radius: number,
    direct: boolean,
    delay = 0
  ): void {
    const stage = this.stage
    if (direct) {
      const hiddenStars = stage.hiddenStars ?? []
      let lit = this.hiddenLit[this.stageIndex] ?? 0
      for (let index = 0; index < hiddenStars.length; index++) {
        const hidden = hiddenStars[index]
        if (
          lit & (1 << index) ||
          !within(hidden, center, radius) ||
          hidden.points <= 0
        ) {
          continue
        }
        lit |= 1 << index
        this.hiddenScore += Math.min(
          hidden.points,
          MAX_SCORE - this.visibleScore - this.hiddenScore
        )
      }
      this.hiddenLit[this.stageIndex] = lit
    }
    for (let index = 0; index < stage.groups.length; index++) {
      if (this.completed & (1 << index)) continue
      const group = stage.groups[index]
      const stars = group.stars
      for (let star = 0; star < stars.length; star++) {
        if (
          this.lit[index] & (1 << star) ||
          !within(stars[star], center, radius)
        ) {
          continue
        }
        this.lit[index] |= 1 << star
        const gold = direct && group.goldStar === star
        const points = this.award(
          stage.value +
            (direct ? (stage.directBonus ?? 0) : 0) +
            (gold ? GOLD_BONUS : 0)
        )
        if (direct) this.hits++
        this.emit(gold ? 'gold' : 'star', stars[star], index, points, delay)
      }
    }
    for (let index = 0; index < stage.groups.length; index++) {
      if (this.completed & (1 << index) || this.lit[index] !== 31) continue
      this.completed |= 1 << index
      this.cleared++
      const bonus = this.award(stage.bonus)
      const origin = stage.groups[index].center
      this.emit('chain', origin, ++this.chain, bonus, delay)
      this.illuminate(
        { x: origin.x * UNITS, y: origin.y * UNITS },
        85,
        false,
        delay + 80
      )
    }
  }
}
