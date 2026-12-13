package tracker

// Kind is what an item is: a steward issue, a task's part or a review.
type Kind string

const (
	KindIssue  Kind = "issue"
	KindPart   Kind = "part"
	KindReview Kind = "review"
)

func Kinds() []Kind { return []Kind{KindIssue, KindPart, KindReview} }

// Category is what an issue is about.
type Category string

const (
	CategoryBug        Category = "bug"
	CategoryFriction   Category = "friction"
	CategoryPermission Category = "permission"
	CategoryKnowledge  Category = "knowledge"
	CategorySecurity   Category = "security"
)

func Categories() []Category {
	return []Category{CategoryBug, CategoryFriction, CategoryPermission, CategoryKnowledge, CategorySecurity}
}

// LeaderOf is the role that leads items of kind.
func LeaderOf(kind Kind) string {
	switch kind {
	case KindPart:
		return RoleForeman
	case KindReview:
		return RoleInspector
	case KindIssue:
	}

	return RoleSteward
}

// KindOf is the kind of item a leader acts on; another role gets issues.
func KindOf(role string) Kind {
	switch role {
	case RoleForeman:
		return KindPart
	case RoleInspector:
		return KindReview
	}

	return KindIssue
}
