package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// RegisterTeamRoutes is mounted below the existing authenticated /api group.
// Team administration is interactive-session-only, including invitation use.
func RegisterTeamRoutes(api *gin.RouterGroup) {
	teams := api.Group("/team")
	teams.Use(func(c *gin.Context) {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "code": "AUTH_SESSION_REQUIRED", "message": "Please sign in again"})
			return
		}
		if err := service.ValidateStepUpIdentity(identity); err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "code": "AUTH_SESSION_REQUIRED", "message": "Please sign in again"})
			return
		}
		c.Set("team_actor_id", identity.UserID)
		c.Next()
	})
	teams.GET("", ListTeams)
	teams.POST("", CreateTeam)
	teams.GET("/invitations/mine", ListMyTeamInvitations)
	teams.POST("/invitations/accept", AcceptTeamInvite)
	teams.POST("/invitations/:invite_id/accept", AcceptDirectTeamInvite)
	teams.POST("/invitations/:invite_id/decline", DeclineTeamInvite)
	teams.GET("/:team_id", GetTeam)
	teams.PATCH("/:team_id", UpdateTeam)
	teams.DELETE("/:team_id", DissolveTeam)
	teams.GET("/:team_id/members", GetTeamMembers)
	teams.PATCH("/:team_id/members/:user_id", UpdateTeamMember)
	teams.POST("/:team_id/members/:user_id/reset-quota", ResetTeamMemberQuota)
	teams.DELETE("/:team_id/members/:user_id", RemoveTeamMember)
	teams.POST("/:team_id/leave", LeaveTeam)
	teams.POST("/:team_id/transfer-ownership", TransferTeamOwnership)
	teams.POST("/:team_id/wallet/deposit", DepositTeamWallet)
	teams.POST("/:team_id/wallet/withdraw", WithdrawTeamWallet)
	teams.GET("/:team_id/wallet/ledger", GetTeamWalletLedger)
	teams.GET("/:team_id/invitations", ListTeamInvitations)
	teams.POST("/:team_id/invitations", CreateTeamInvite)
	teams.DELETE("/:team_id/invitations/:invite_id", RevokeTeamInvite)
	teams.GET("/:team_id/keys", ListTeamKeys)
	teams.POST("/:team_id/keys", CreateTeamKey)
	teams.PUT("/:team_id/keys/:token_id", UpdateTeamKey)
	teams.DELETE("/:team_id/keys/:token_id", DeleteTeamKey)
	teams.GET("/:team_id/usage", GetTeamUsage)
}

func teamPathID(c *gin.Context, name string) int {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, model.ErrTeamInput)
		c.Abort()
		return 0
	}
	return id
}

func teamResult(c *gin.Context, result any, err error) {
	if err == nil {
		common.ApiSuccess(c, result)
		return
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, model.ErrTeamForbidden):
		status = http.StatusForbidden
	case errors.Is(err, model.ErrTeamInput):
		status = http.StatusBadRequest
	case errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusNotFound
	case errors.Is(err, model.ErrTeamQuota), errors.Is(err, model.ErrTeamConflict), errors.Is(err, model.ErrTeamBusy), errors.Is(err, model.ErrTeamFunded), errors.Is(err, model.ErrWalletInsufficient), errors.Is(err, model.ErrWalletConflict):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError {
		common.ApiErrorStatus(c, status, common.NewMessage("Please try again later."))
		return
	}
	common.ApiErrorStatus(c, status, err)
}

func ListTeams(c *gin.Context) {
	actorID := c.GetInt("team_actor_id")
	data, err := model.ListUserTeams(actorID)
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	type summary struct {
		model.Team
		MyRole       string `json:"my_role"`
		MyQuotaLimit int    `json:"my_quota_limit"`
		MyUsedQuota  int    `json:"my_used_quota"`
		MemberCount  int    `json:"member_count"`
	}
	result := make([]summary, 0, len(data))
	ids := make([]int, 0, len(data))
	for _, team := range data {
		ids = append(ids, team.ID)
	}
	var members []model.TeamMember
	if len(ids) > 0 {
		err = model.DB.Where("team_id IN ? AND status <> ?", ids, model.TeamMemberRemoved).Find(&members).Error
		if err != nil {
			teamResult(c, nil, err)
			return
		}
	}
	counts := make(map[int]int, len(data))
	mine := make(map[int]model.TeamMember, len(data))
	for _, member := range members {
		counts[member.TeamID]++
		if member.UserID == actorID {
			mine[member.TeamID] = member
		}
	}
	for _, team := range data {
		actor := mine[team.ID]
		result = append(result, summary{Team: team, MyRole: actor.Role, MyQuotaLimit: actor.QuotaLimit, MyUsedQuota: actor.UsedQuota, MemberCount: counts[team.ID]})
	}
	teamResult(c, result, nil)
}
func CreateTeam(c *gin.Context) {
	var input model.TeamCreate
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	data, err := model.CreateTeam(c.GetInt("team_actor_id"), input)
	teamResult(c, data, err)
}
func GetTeam(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	data, err := model.GetTeam(id, c.GetInt("team_actor_id"))
	teamResult(c, data, err)
}
func UpdateTeam(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	var input model.TeamUpdate
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	data, err := model.UpdateTeam(id, c.GetInt("team_actor_id"), input)
	teamResult(c, data, err)
}
func GetTeamMembers(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	data, err := model.ListTeamMembers(id, c.GetInt("team_actor_id"))
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	type memberView struct {
		model.TeamMember
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	}
	ids := make([]int, 0, len(data))
	for _, member := range data {
		ids = append(ids, member.UserID)
	}
	var users []model.User
	if len(ids) > 0 {
		err = model.DB.Select("id", "username", "display_name").Where("id IN ? AND subsite_id = ?", ids, c.GetInt("user_subsite_id")).Find(&users).Error
		if err != nil {
			teamResult(c, nil, err)
			return
		}
	}
	names := make(map[int]model.User, len(users))
	for _, user := range users {
		names[user.Id] = user
	}
	result := make([]memberView, 0, len(data))
	for _, member := range data {
		user := names[member.UserID]
		result = append(result, memberView{TeamMember: member, Username: user.Username, DisplayName: user.DisplayName})
	}
	teamResult(c, result, nil)
}
func UpdateTeamMember(c *gin.Context) {
	id, target := teamPathID(c, "team_id"), teamPathID(c, "user_id")
	if id == 0 || target == 0 {
		return
	}
	var input model.TeamMemberUpdate
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	data, err := model.UpdateTeamMember(id, c.GetInt("team_actor_id"), target, input)
	teamResult(c, data, err)
}
func RemoveTeamMember(c *gin.Context) {
	id, target := teamPathID(c, "team_id"), teamPathID(c, "user_id")
	if id == 0 || target == 0 {
		return
	}
	status := model.TeamMemberRemoved
	_, err := model.UpdateTeamMember(id, c.GetInt("team_actor_id"), target, model.TeamMemberUpdate{Status: &status})
	teamResult(c, true, err)
}
func ResetTeamMemberQuota(c *gin.Context) {
	id, target := teamPathID(c, "team_id"), teamPathID(c, "user_id")
	if id == 0 || target == 0 {
		return
	}
	teamResult(c, true, model.ResetTeamMemberQuota(id, c.GetInt("team_actor_id"), target))
}
func LeaveTeam(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	teamResult(c, true, model.LeaveTeam(id, c.GetInt("team_actor_id")))
}

type teamWalletInput struct {
	Amount int    `json:"amount"`
	RefID  string `json:"ref_id"`
	Note   string `json:"note"`
}
type teamWalletProofContext struct {
	TeamID int    `json:"team_id"`
	Action string `json:"action"`
	Amount int    `json:"amount"`
	RefID  string `json:"ref_id"`
	Note   string `json:"note"`
}
type teamOwnershipProofContext struct {
	TeamID   int    `json:"team_id"`
	Action   string `json:"action"`
	TargetID int    `json:"target_id"`
}
type teamKeyProofContext struct {
	TeamID  int                    `json:"team_id"`
	Action  string                 `json:"action"`
	TokenID int                    `json:"token_id"`
	Grant   service.TeamTokenGrant `json:"grant"`
}

func requireTeamProof(c *gin.Context, scope string, context any) bool {
	raw, err := common.Marshal(context)
	if err != nil {
		teamResult(c, nil, err)
		return false
	}
	return middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: scope, Context: raw}) != nil
}

func teamWalletTransfer(c *gin.Context, action string) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	var input teamWalletInput
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	if !requireTeamProof(c, "team.wallet", teamWalletProofContext{TeamID: id, Action: action, Amount: input.Amount, RefID: input.RefID, Note: input.Note}) {
		return
	}
	data, err := model.TransferTeamWallet(id, c.GetInt("team_actor_id"), input.Amount, action, input.RefID, input.Note)
	teamResult(c, data, err)
}
func DepositTeamWallet(c *gin.Context)  { teamWalletTransfer(c, "deposit") }
func WithdrawTeamWallet(c *gin.Context) { teamWalletTransfer(c, "withdraw") }
func GetTeamWalletLedger(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	page := common.GetPageQuery(c)
	data, err := model.ListTeamWalletEntries(id, c.GetInt("team_actor_id"), page.GetStartIdx(), page.GetPageSize(), c.Query("ref_id"))
	teamResult(c, data, err)
}
func DissolveTeam(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	if !requireTeamProof(c, "team.ownership", teamOwnershipProofContext{TeamID: id, Action: "dissolve"}) {
		return
	}
	teamResult(c, true, model.DissolveTeam(id, c.GetInt("team_actor_id")))
}
func TransferTeamOwnership(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	var input struct {
		TargetID int `json:"target_id"`
	}
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	if !requireTeamProof(c, "team.ownership", teamOwnershipProofContext{TeamID: id, Action: "transfer", TargetID: input.TargetID}) {
		return
	}
	teamResult(c, true, model.TransferTeamOwnership(id, c.GetInt("team_actor_id"), input.TargetID))
}
func CreateTeamInvite(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	var input model.TeamInviteInput
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	data, err := model.CreateTeamInvitation(id, c.GetInt("team_actor_id"), input)
	teamResult(c, data, err)
}
func AcceptTeamInvite(c *gin.Context) {
	var input struct {
		Token string `json:"token"`
	}
	if c.ShouldBindJSON(&input) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	data, err := model.AcceptTeamInvitation(input.Token, c.GetInt("team_actor_id"))
	teamResult(c, data, err)
}
func AcceptDirectTeamInvite(c *gin.Context) {
	id := teamPathID(c, "invite_id")
	if id == 0 {
		return
	}
	data, err := model.AcceptTeamInvitationID(id, c.GetInt("team_actor_id"))
	teamResult(c, data, err)
}
func DeclineTeamInvite(c *gin.Context) {
	id := teamPathID(c, "invite_id")
	if id == 0 {
		return
	}
	teamResult(c, true, model.DeclineTeamInvitation(id, c.GetInt("team_actor_id")))
}
func ListTeamInvitations(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	data, err := model.ListTeamInvitations(id, c.GetInt("team_actor_id"))
	teamResult(c, data, err)
}
func ListMyTeamInvitations(c *gin.Context) {
	data, err := model.ListPersonalTeamInvitations(c.GetInt("team_actor_id"))
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	type invitationView struct {
		model.TeamInvitation
		TeamName string `json:"team_name"`
	}
	ids := make([]int, 0, len(data))
	for _, invitation := range data {
		ids = append(ids, invitation.TeamID)
	}
	var teams []model.Team
	if len(ids) > 0 {
		err = model.DB.Select("id", "name").Where("id IN ? AND subsite_id = ?", ids, c.GetInt("user_subsite_id")).Find(&teams).Error
		if err != nil {
			teamResult(c, nil, err)
			return
		}
	}
	names := make(map[int]string, len(teams))
	for _, team := range teams {
		names[team.ID] = team.Name
	}
	result := make([]invitationView, 0, len(data))
	for _, invitation := range data {
		result = append(result, invitationView{TeamInvitation: invitation, TeamName: names[invitation.TeamID]})
	}
	teamResult(c, result, nil)
}
func RevokeTeamInvite(c *gin.Context) {
	id, invite := teamPathID(c, "team_id"), teamPathID(c, "invite_id")
	if id == 0 || invite == 0 {
		return
	}
	teamResult(c, true, model.RevokeTeamInvitation(id, c.GetInt("team_actor_id"), invite))
}
func ListTeamKeys(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	data, err := model.ListTeamTokens(id, c.GetInt("team_actor_id"))
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	items := make([]*model.Token, 0, len(data))
	for i := range data {
		items = append(items, &data[i])
	}
	teamResult(c, buildMaskedTokenResponses(items), nil)
}
func CreateTeamKey(c *gin.Context) { teamKeyWrite(c, false) }
func UpdateTeamKey(c *gin.Context) { teamKeyWrite(c, true) }
func teamKeyWrite(c *gin.Context, update bool) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	tokenID, action := 0, "create"
	if update {
		tokenID = teamPathID(c, "token_id")
		if tokenID == 0 {
			return
		}
		action = "update"
	}
	var grant service.TeamTokenGrant
	if c.ShouldBindJSON(&grant) != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	grantUserID := c.GetInt("team_actor_id")
	if update {
		items, err := model.ListTeamTokens(id, grantUserID)
		if err != nil {
			teamResult(c, nil, err)
			return
		}
		grantUserID = 0
		for _, item := range items {
			if item.Id == tokenID {
				grantUserID = item.UserId
				break
			}
		}
		if grantUserID == 0 {
			teamResult(c, nil, model.ErrTeamForbidden)
			return
		}
	}
	token, err := service.TeamTokenFromGrant(grantUserID, grant)
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	if !requireTeamProof(c, "team.key", teamKeyProofContext{TeamID: id, Action: action, TokenID: tokenID, Grant: grant}) {
		return
	}
	if update {
		teamResult(c, true, model.UpdateTeamToken(id, c.GetInt("team_actor_id"), tokenID, token))
		return
	}
	key, err := common.GenerateKey()
	if err != nil {
		teamResult(c, nil, err)
		return
	}
	token.Key = key
	created, err := model.CreateTeamToken(id, c.GetInt("team_actor_id"), token)
	if err == nil {
		created.Key = key
	}
	teamResult(c, created, err)
}
func DeleteTeamKey(c *gin.Context) {
	id, tokenID := teamPathID(c, "team_id"), teamPathID(c, "token_id")
	if id == 0 || tokenID == 0 {
		return
	}
	teamResult(c, true, model.RevokeTeamToken(id, c.GetInt("team_actor_id"), tokenID))
}
func GetTeamUsage(c *gin.Context) {
	id := teamPathID(c, "team_id")
	if id == 0 {
		return
	}
	start, err := strconv.ParseInt(c.DefaultQuery("start_timestamp", strconv.FormatInt(common.GetTimestamp()-30*86400, 10)), 10, 64)
	if err != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	end, err := strconv.ParseInt(c.DefaultQuery("end_timestamp", strconv.FormatInt(common.GetTimestamp(), 10)), 10, 64)
	if err != nil {
		teamResult(c, nil, model.ErrTeamInput)
		return
	}
	page := common.GetPageQuery(c)
	items, summary, err := model.GetTeamUsage(id, c.GetInt("team_actor_id"), start, end, page.GetStartIdx(), page.GetPageSize())
	teamResult(c, gin.H{"items": items, "summary": summary}, err)
}
