import { useQuery } from '@tanstack/react-query'
import type { SetupField } from '@/api/addonSetup'
import { listMembers } from '@/api/household'
import { Button, Input, Select, Switch } from '@/components/ui'
import { fieldLabel, optionsOf, valueOf, type Edits } from '@/lib/addonSetup'

interface FieldProps {
  field: SetupField
  edits: Edits
  error?: string
  disabled: boolean
  onEdit: (key: string, value: string | null) => void
}

const ONLY_YOU = 'Only for you.'

/** hintOf is the add-on's own help line, and whose the value is. */
function hintOf(f: SetupField): string | undefined {
  const d = f.description.trim()
  const help = d && d !== fieldLabel(f) ? (/[.!?)]$/.test(d) ? d : `${d}.`) : ''
  return [help, f.scope === 'user' && ONLY_YOU].filter(Boolean).join(' ') || undefined
}

/** SecretField is a password or key: never shown back, so a saved one is "Set" with an empty field to replace it. */
export function SecretField({ field: f, edits, error, disabled, onEdit }: FieldProps) {
  const removing = edits[f.key] === null
  return (
    <div className="flex flex-wrap items-end gap-x-3 gap-y-2">
      <Input
        wrapperClassName="min-w-0 flex-1 basis-60"
        label={f.is_set && !removing ? `${fieldLabel(f)} (Set)` : fieldLabel(f)}
        type="password"
        autoComplete="new-password"
        spellCheck={false}
        placeholder={removing ? 'Removed when you save' : f.is_set ? 'Type a new one to change it' : undefined}
        hint={hintOf(f)}
        error={error}
        value={edits[f.key] ?? ''}
        disabled={disabled}
        onChange={(e) => onEdit(f.key, e.target.value)}
      />
      {f.is_set && (
        <Button size="sm" variant="ghost" disabled={disabled} aria-label={`${removing ? 'Keep' : 'Remove'} ${fieldLabel(f)}`} onClick={() => onEdit(f.key, removing ? '' : null)}>
          {removing ? 'Keep' : 'Remove'}
        </Button>
      )}
    </div>
  )
}

/** ChoiceField is a setting that isn't secret: a picker of the real options where there are any, else text. */
export function ChoiceField({ field: f, edits, error, disabled, onEdit, onPick, householdId }: FieldProps & { onPick: (f: SetupField, value: string) => void; householdId: string }) {
  const members = useQuery({ queryKey: ['household-members', householdId], queryFn: () => listMembers(householdId), enabled: f.value_type === 'user', staleTime: 60_000, retry: false })
  const label = fieldLabel(f)
  const value = valueOf(f, edits)
  if (f.value_type === 'bool') {
    return <Switch label={label} description={hintOf(f)} checked={value.toLowerCase() === 'true'} disabled={disabled} onCheckedChange={(on) => onEdit(f.key, String(on))} />
  }
  const options =
    f.value_type === 'user' && members.data
      ? members.data.map((m) => ({ value: String(m.user_id), label: m.display_name || m.username }))
      : optionsOf(f)
  if (options) {
    return (
      <Select
        label={label}
        hint={hintOf(f)}
        error={error}
        value={value}
        disabled={disabled}
        options={f.required && value ? options : [{ value: '', label: 'Not set' }, ...options]}
        onValueChange={(v) => onPick(f, v)}
      />
    )
  }
  return (
    <Input
      label={label}
      hint={hintOf(f)}
      error={error}
      inputMode={f.value_type === 'int' ? 'numeric' : undefined}
      autoComplete="off"
      value={value}
      disabled={disabled}
      onChange={(e) => onEdit(f.key, e.target.value)}
    />
  )
}
