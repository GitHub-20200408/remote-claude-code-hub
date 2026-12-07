import type { Workspace } from '../../services/api/client'

export function isWorkspaceValid(workspace: Workspace): boolean {
  return Boolean(workspace.last_validated_at) && !workspace.last_validation_error
}
