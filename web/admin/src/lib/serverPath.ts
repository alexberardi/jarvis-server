/** childPath joins a folder name to the server path it is in (a Windows server uses backslashes). */
export function childPath(parent: string, name: string): string {
  const sep = parent.includes('\\') && !parent.includes('/') ? '\\' : '/'
  return parent.endsWith(sep) ? parent + name : parent + sep + name
}
