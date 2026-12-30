// Server records in the shape the shared screens read.
import { reserved } from '../../dashboard/envImport.js'

export const databaseFrom = ({ name, connectionDatabase, engine, main, owner, variables, users, status, sizeBytes, applied, removing, migrations }) =>
  ({ name, connectionDatabase, engine, main, owner, variables, users, status, sizeBytes, applied: !!applied, removing: !!removing, migrations: migrations || '' })

// Keelstead keeps these itself, so they have no actions.
export const variablesFrom = (x) => x.variables.map((v) => ({ ...v, managed: reserved.test(v.name) || !!x.managed?.includes(v.name) }))
