export const wordpressRollback = 'The code goes back, the database does not.'
export const wordpressPromotion = 'Orders, customers and content of the live site stay as they are.'
export const english = {label:'English',value:'en_US'}
export const modes = {
  Standard: 'Install them in wp-admin or here. To undo a change, restore a backup.',
  Managed: 'Install them only here. Each change is a version, and Roll back returns the code. The database does not go back.'
}
export const addressChange = 'Keelstead also changes the address inside the database. A backup runs first.'
export const fullCopy = 'Copies the whole database, with customer data. Only you can open the copy. It cannot send mail, take payments or reach other services.'
export const managedWarning = 'Keelstead makes a backup, copies your present plugins and themes into a new version and then locks them. Settings and active plugins stay.'
export const standardWarning = 'WordPress can then change its plugins and themes. Somebody who gets into wp-admin can add code.'
export function generatePassword() {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
  return Array.from(crypto.getRandomValues(new Uint8Array(24)), n => alphabet[n & 63]).join('')
}
export function changeText(change) {
  const {item, action} = change
  return action === 'Update' ? item.name + ' ' + item.version + ' → ' + item.next :
    action + ' · ' + item.name + ' ' + item.version
}
// Never render a source line, assignment or object from the project check.
export function variableNames(reads) {
  if (!Array.isArray(reads)) return []
  return [...new Set(reads.filter(name=>typeof name==='string' && /^[A-Za-z_][A-Za-z0-9_]*$/.test(name)))]
}

// The runtime settings of a WordPress say where it comes from and that its
// uploads are kept.
export function wordpressRow([key, value], wp) {
  if (!wp.project && key === 'Uploads' && value === 'Disabled') return [key, 'Kept in wp-content/uploads']
  if (value && value !== '—' || wp.project && key !== 'Build preset') return [key, value]
  return [key, { 'Build preset': 'WordPress', Source: 'New WordPress' }[key] || value]
}
