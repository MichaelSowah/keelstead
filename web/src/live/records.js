// Server records in the shape the shared screens read.
export const databaseFrom = ({ name, connectionDatabase, engine, main, owner, variables, users, status, sizeBytes, applied, removing, migrations }) =>
  ({ name, connectionDatabase, engine, main, owner, variables, users, status, sizeBytes, applied: !!applied, removing: !!removing, migrations: migrations || '' })

const reserved = /^(PGHOST|PGUSER|PGPASSWORD|PGDATABASE|PGPORT|PGSERVICE|PGSERVICEFILE)$/
// Keelstead keeps these itself, so they have no actions.
export const variablesFrom = (x) => x.variables.map((v) => ({ ...v, managed: reserved.test(v.name) || !!x.managed?.includes(v.name) }))
