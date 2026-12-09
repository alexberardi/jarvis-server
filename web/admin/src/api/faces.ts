import { apiClient } from './client'

const CC = '/api/cc/api/v0'
export const facesKey = (hh: string) => ['faces', hh]
export const strangersKey = (hh: string) => ['faces', hh, 'strangers']

const base = (hh: string) => `${CC}/households/${encodeURIComponent(hh)}/faces`

/** A household's facial recognition (docs/cc/faces.md). */
export interface FacesState {
  enabled: boolean
  /** People you may know: strangers' faces are kept for review. */
  strangers: boolean
  unreviewed_days: number
  /** The D4 warning's acceptance; null before anyone accepted it. */
  accepted: { by: number; at: string; region: string } | null
  models_installed: boolean
  guests: FaceGuest[]
  /** How many faces the signed-in member has enrolled. */
  my_faces: number
  /** Of those, the faces an admin saved to the signed-in member, one entry per save. */
  added_faces: AddedFaces[]
  /** The signed-in member's faces learned at the door (embeddings only), apart from my_faces. */
  learned_faces: number
  /** Whether Jarvis learns the signed-in member's face at the door. */
  learn: boolean
}

/** Faces an admin saved to a member from People you may know ("This is [member]"). */
export interface AddedFaces {
  /** The People you may know entry they came from. */
  id: string
  by: number
  by_name: string
  at: string
  faces: number
}

export interface FaceGuest {
  id: string
  name: string
  faces: number
  /** Their newest face, for its picture; 0 with none. */
  face_id: number
}

export interface Stranger {
  id: string
  faces: number
  visits: number
  first_seen: string
  last_seen: string
  face_id: number
  /** An unsure match's closest members and guests, best first ("Who was this?"); empty otherwise. */
  guesses: FaceGuess[]
}

export interface FaceGuess {
  kind: 'member' | 'guest'
  /** The member's user id, or the guest's id. */
  id: string
  name: string
}

export interface FacesUpdate {
  enabled: boolean
  strangers: boolean
  unreviewed_days: number
  accept_warning?: boolean
  region?: string
}

/** Each photo's problem by its number (1-based), when it couldn't be used. */
export interface EnrolResult {
  added: number
  problems: Record<string, string>
}

export async function getFaces(hh: string): Promise<FacesState> {
  return (await apiClient.get(base(hh))).data
}

export async function putFaces(hh: string, u: FacesUpdate): Promise<FacesState> {
  return (await apiClient.put(base(hh), u)).data
}

export async function listStrangers(hh: string): Promise<Stranger[]> {
  return (await apiClient.get(`${base(hh)}/strangers`)).data.strangers
}

export async function strangerFaces(hh: string, group: string): Promise<{ id: number; seen_at: string }[]> {
  return (await apiClient.get(`${base(hh)}/strangers/${encodeURIComponent(group)}`)).data.faces
}

export async function saveStranger(hh: string, group: string, name: string): Promise<string> {
  return (await apiClient.post(`${base(hh)}/strangers/${encodeURIComponent(group)}/guest`, { name })).data.guest_id
}

/** saveStrangerToGuest adds a stranger's faces to a guest who already exists (a returning guest). */
export async function saveStrangerToGuest(hh: string, group: string, guestId: string): Promise<void> {
  await apiClient.post(`${base(hh)}/strangers/${encodeURIComponent(group)}/guest`, { guest_id: guestId })
}

export async function ignoreStranger(hh: string, group: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/strangers/${encodeURIComponent(group)}`)
}

/** claimStranger saves a stranger to the caller, or (household admins) to the member userId. */
export async function claimStranger(hh: string, group: string, userId?: number): Promise<void> {
  await apiClient.post(`${base(hh)}/strangers/${encodeURIComponent(group)}/claim`, userId === undefined ? undefined : { user_id: userId })
}

/** removeAddedFaces deletes faces an admin saved to the caller; their own enrolment stays. */
export async function removeAddedFaces(hh: string, group: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/me/added/${encodeURIComponent(group)}`)
}

/** setFaceLearning turns learning the caller's face at the door on or off; learned faces stay. */
export async function setFaceLearning(hh: string, learn: boolean): Promise<FacesState> {
  return (await apiClient.put(`${base(hh)}/me`, { learn })).data
}

/** forgetLearnedFaces deletes the caller's faces learned at the door, and nothing else. */
export async function forgetLearnedFaces(hh: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/me/learned`)
}

export async function splitFace(hh: string, faceId: number): Promise<string> {
  return (await apiClient.post(`${base(hh)}/pictures/${faceId}/split`)).data.group
}

export async function facePicture(hh: string, faceId: number, signal?: AbortSignal): Promise<Blob> {
  return (await apiClient.get(`${base(hh)}/pictures/${faceId}`, { responseType: 'blob', signal })).data
}

function photoForm(photos: File[], name?: string): FormData {
  const f = new FormData()
  if (name !== undefined) f.append('name', name)
  for (const p of photos) f.append('photo', p)
  return f
}

// Enrolment describes faces with the models, a few seconds for five photos.
const enrolTimeout = 60000

export async function addGuest(hh: string, name: string, photos: File[]): Promise<EnrolResult> {
  return (await apiClient.post(`${base(hh)}/guests`, photoForm(photos, name), { timeout: enrolTimeout })).data
}

export async function removeGuest(hh: string, id: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/guests/${encodeURIComponent(id)}`)
}

export async function enrolMe(hh: string, photos: File[]): Promise<EnrolResult> {
  return (await apiClient.post(`${base(hh)}/me`, photoForm(photos), { timeout: enrolTimeout })).data
}

export async function forgetMe(hh: string): Promise<void> {
  await apiClient.delete(`${base(hh)}/me`)
}
