export function directories(plain) {
  return plain ? ['.', 'assets'] : ['.', 'public', 'public/assets', 'resources', 'storage', 'vendor']
}
