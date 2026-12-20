package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

func New(db DB) *dbgen.Queries { return dbgen.New(db) }

type (
	Queries                                  = dbgen.Queries
	CreateHouseholdSpace                     = dbgen.CreateHouseholdSpaceParams
	CreateHousehold                          = dbgen.CreateHouseholdParams
	CreateMembership                         = dbgen.CreateMembershipParams
	InsertHouseholdMembershipEvent           = dbgen.InsertHouseholdMembershipEventParams
	ListHouseholdMembers                     = dbgen.ListHouseholdMembersParams
	RenameHouseholdSpace                     = dbgen.RenameHouseholdSpaceParams
	GetActiveHouseholdMember                 = dbgen.GetActiveHouseholdMemberParams
	LeaveHouseholdMembershipParams           = dbgen.LeaveHouseholdMembershipParams
	ArchiveEmptyHouseholdParams              = dbgen.ArchiveEmptyHouseholdParams
	RemoveHouseholdMember                    = dbgen.RemoveHouseholdMemberParams
	UpdateHouseholdMemberRole                = dbgen.UpdateHouseholdMemberRoleParams
	InsertHouseholdInvitation                = dbgen.InsertHouseholdInvitationParams
	GetHouseholdInvitationInSpace            = dbgen.GetHouseholdInvitationInSpaceParams
	ListPendingHouseholdInvitations          = dbgen.ListPendingHouseholdInvitationsRow
	LockHouseholdInvitation                  = dbgen.LockHouseholdInvitationParams
	LockPendingHouseholdInvitationByEmail    = dbgen.LockPendingHouseholdInvitationByEmailParams
	ExpireHouseholdInvitation                = dbgen.ExpireHouseholdInvitationParams
	RevokeHouseholdInvitation                = dbgen.RevokeHouseholdInvitationParams
	RespondHouseholdInvitation               = dbgen.RespondHouseholdInvitationParams
	HouseholdHasActiveMemberEmail            = dbgen.HouseholdHasActiveMemberEmailParams
	HouseholdInvitationUsage                 = dbgen.HouseholdInvitationUsageParams
	HouseholdInvitationUsageRow              = dbgen.HouseholdInvitationUsageRow
	HouseholdInvitationSendState             = dbgen.HouseholdInvitationSendStateParams
	HouseholdInvitationSendStateRow          = dbgen.HouseholdInvitationSendStateRow
	GetInvitationActorEmail                  = dbgen.GetInvitationActorEmailRow
	GetPendingInvitationForEmailByID         = dbgen.GetPendingInvitationForEmailByIDParams
	PreviewHouseholdInvitationByTokenHash    = dbgen.PreviewHouseholdInvitationByTokenHashParams
	GetOtherActiveHouseholdMembershipForUser = dbgen.GetOtherActiveHouseholdMembershipForUserParams
	LockHouseholdMembershipForUser           = dbgen.LockHouseholdMembershipForUserParams
	ReactivateHouseholdMembership            = dbgen.ReactivateHouseholdMembershipParams

	InsertHouseholdInvitationParams                     = dbgen.InsertHouseholdInvitationParams
	GetHouseholdInvitationInSpaceParams                 = dbgen.GetHouseholdInvitationInSpaceParams
	LockHouseholdInvitationParams                       = dbgen.LockHouseholdInvitationParams
	LockPendingHouseholdInvitationByEmailParams         = dbgen.LockPendingHouseholdInvitationByEmailParams
	ExpireHouseholdInvitationParams                     = dbgen.ExpireHouseholdInvitationParams
	RevokeHouseholdInvitationParams                     = dbgen.RevokeHouseholdInvitationParams
	RespondHouseholdInvitationParams                    = dbgen.RespondHouseholdInvitationParams
	HouseholdHasActiveMemberEmailParams                 = dbgen.HouseholdHasActiveMemberEmailParams
	HouseholdInvitationUsageParams                      = dbgen.HouseholdInvitationUsageParams
	HouseholdInvitationSendStateParams                  = dbgen.HouseholdInvitationSendStateParams
	GetPendingInvitationForEmailByIDParams              = dbgen.GetPendingInvitationForEmailByIDParams
	PreviewHouseholdInvitationByTokenHashParams         = dbgen.PreviewHouseholdInvitationByTokenHashParams
	GetOtherActiveHouseholdMembershipForUserParams      = dbgen.GetOtherActiveHouseholdMembershipForUserParams
	CreateMembershipParams                              = dbgen.CreateMembershipParams
	InsertHouseholdMembershipEventParams                = dbgen.InsertHouseholdMembershipEventParams
	LockHouseholdMembershipForUserParams                = dbgen.LockHouseholdMembershipForUserParams
	ReactivateHouseholdMembershipParams                 = dbgen.ReactivateHouseholdMembershipParams
	RevokePendingHouseholdInvitationsForUserEmailParams = dbgen.RevokePendingHouseholdInvitationsForUserEmailParams
)
