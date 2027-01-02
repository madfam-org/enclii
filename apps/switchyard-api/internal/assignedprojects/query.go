package assignedprojects

import (
	"context"
	"database/sql"
)

type project struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	ServiceCount int       `json:"service_count"`
	Services     []service `json:"services"`
}

type service struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// A single snapshot checks every assignment before returning any names. The
// issuer/subject pair is unique in users. Membership begins when the row is
// added on acceptance (team_members.accepted_at is nullable even then).
// EXISTS avoids multiplying services when more than one grant applies.
const inventoryQuery = `
    SELECT p.id, p.name, s.id, s.name, s.type
      FROM users u
      JOIN team_members tm ON tm.user_id = u.id
      JOIN projects p ON p.team_id = tm.team_id
      LEFT JOIN services s ON s.project_id = p.id
     WHERE u.oidc_issuer = $1 AND u.oidc_subject = $2 AND u.active
       AND tm.team_id = $3::uuid AND tm.joined_at <= NOW()
       AND (tm.accepted_at IS NULL OR tm.accepted_at <= NOW())
       AND tm.role IN ('owner', 'admin', 'member', 'viewer')
       AND p.id = ANY($4::uuid[])
       AND EXISTS (
           SELECT 1 FROM project_access pa
            WHERE pa.user_id = u.id AND pa.project_id = p.id
              AND pa.environment_id IS NULL
              AND pa.role IN ('admin', 'developer', 'viewer')
              AND pa.granted_at <= NOW()
              AND (pa.expires_at IS NULL OR pa.expires_at > NOW())
       )
     ORDER BY p.name, p.id, s.name, s.id`

func (s *reader) load(ctx context.Context, subject string) ([]project, error) {
	rows, err := s.db.QueryContext(ctx, inventoryQuery, s.issuer, subject, s.team, s.projects)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var projects []project
	for rows.Next() {
		var id, name string
		var serviceID, serviceName, kind sql.NullString
		if err := rows.Scan(&id, &name, &serviceID, &serviceName, &kind); err != nil {
			return nil, err
		}
		if len(projects) == 0 || projects[len(projects)-1].ID != id {
			projects = append(projects, project{ID: id, Name: name, Services: []service{}})
		}
		if serviceID.Valid {
			p := &projects[len(projects)-1]
			p.Services = append(p.Services, service{ID: serviceID.String, Name: serviceName.String, Type: kind.String})
			p.ServiceCount = len(p.Services)
		}
	}
	return projects, rows.Err()
}
