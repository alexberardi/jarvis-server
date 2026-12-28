// A camera's areas (docs/cc/porch-feed.md assumption 3): polygons on its picture, in 0..1
// coordinates (x right, y down). The limits match the server's (internal/modules/cc/porch/areas.go).

export type Point = [number, number]

export interface Area {
  id: string
  kind: string
  points: Point[]
  /** "Record clips": a video of anyone who steps in is kept, and the household gets a push (porch-feed D6). */
  record?: boolean
}

/** The kinds the server accepts, in the order the editor offers them, with their labels. */
export const KINDS = [
  { value: 'porch', label: 'Porch' },
  { value: 'path', label: 'Path' },
  { value: 'driveway', label: 'Driveway' },
  { value: 'curb', label: 'Curb' },
  { value: 'street', label: 'Street' },
  { value: 'bin', label: 'Bin' },
]

export const MAX_AREAS = 16
export const MIN_POINTS = 3
export const MAX_POINTS = 32
const ID = /^[A-Za-z0-9_-]{1,40}$/

export function kindLabel(kind: string): string {
  return KINDS.find((k) => k.value === kind)?.label ?? kind
}

/** validateAreas is the server's check, so a save it would refuse is stopped with a plain reason. */
export function validateAreas(areas: Area[]): string | null {
  if (areas.length > MAX_AREAS) return `A camera can have at most ${MAX_AREAS} areas.`
  const seen = new Set<string>()
  for (const a of areas) {
    const name = kindLabel(a.kind)
    if (!ID.test(a.id) || seen.has(a.id)) return `The ${name} area has an invalid name.`
    seen.add(a.id)
    if (!KINDS.some((k) => k.value === a.kind)) return `"${a.kind}" is not a kind of area.`
    if (a.points.length < MIN_POINTS) return `The ${name} area needs at least ${MIN_POINTS} points.`
    if (a.points.length > MAX_POINTS) return `The ${name} area can have at most ${MAX_POINTS} points.`
    if (!a.points.every(([x, y]) => x >= 0 && x <= 1 && y >= 0 && y <= 1)) return `The ${name} area goes outside the picture.`
  }
  return null
}

/** needsApproach: people come to the door through a porch or path area; without one, nobody is seen arriving. */
export function needsApproach(areas: Area[]): boolean {
  return areas.length > 0 && !areas.some((a) => a.kind === 'porch' || a.kind === 'path')
}

/** newID is the first free `<kind>`, `<kind>-2`, ... among areas. */
export function newID(kind: string, areas: Area[]): string {
  const used = new Set(areas.map((a) => a.id))
  let id = kind
  for (let n = 2; used.has(id); n++) id = `${kind}-${n}`
  return id
}

/** clampPoint keeps a point on the picture, rounded to 4 places (a tenth of a pixel on a 4K frame). */
export function clampPoint(x: number, y: number): Point {
  const c = (v: number) => Math.round(Math.min(1, Math.max(0, v)) * 1e4) / 1e4
  return [c(x), c(y)]
}

/** toPicture is a pointer position as a point on the picture's box. */
export function toPicture(clientX: number, clientY: number, box: { left: number; top: number; width: number; height: number }): Point {
  return clampPoint((clientX - box.left) / box.width, (clientY - box.top) / box.height)
}
