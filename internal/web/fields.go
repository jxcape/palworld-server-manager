package web

// fieldMeta describes one setting surfaced in the panel form. It is pure
// presentation metadata; the value type (int/float/bool/...) comes from the
// config package so there is a single source of truth for formatting.
type fieldMeta struct {
	Key     string
	Label   string
	Help    string
	Options []string // non-nil for enum selects
}

// curatedFields is the subset of OptionSettings people actually tune, in the
// order they appear in the panel. Every label carries the real ini key and a
// one-line plain explanation — honest terms, not dumbed down.
var curatedFields = []fieldMeta{
	{Key: "ServerName", Label: "서버 이름 (ServerName)", Help: "서버 목록에 표시되는 이름."},
	{Key: "ServerDescription", Label: "서버 소개 (ServerDescription)", Help: "서버 목록에 함께 뜨는 설명 문구."},
	{Key: "ServerPassword", Label: "접속 비밀번호 (ServerPassword)", Help: "비우면 누구나 접속. 채우면 이 암호를 아는 사람만 들어옴."},
	{Key: "AdminPassword", Label: "관리자 비밀번호 (AdminPassword)", Help: "RCON·REST 관리 명령을 쓰려면 필요."},
	{Key: "ServerPlayerMaxNum", Label: "최대 인원 (ServerPlayerMaxNum)", Help: "동시 접속 상한. 최대 32."},
	{Key: "PublicPort", Label: "공개 포트 (PublicPort)", Help: "기본 8211/UDP. 친구는 이 포트로 접속한다."},
	{Key: "DeathPenalty", Label: "사망 페널티 (DeathPenalty)", Help: "죽을 때 잃는 것. None=없음 / Item=아이템 / ItemAndEquipment=장비까지 / All=팰까지.",
		Options: []string{"None", "Item", "ItemAndEquipment", "All"}},
	{Key: "ExpRate", Label: "경험치 배율 (ExpRate)", Help: "1=기본, 2=두 배로 성장."},
	{Key: "PalCaptureRate", Label: "팰 포획률 (PalCaptureRate)", Help: "높을수록 팰이 잘 잡힌다."},
	{Key: "PalSpawnNumRate", Label: "팰 스폰량 (PalSpawnNumRate)", Help: "필드에 돌아다니는 팰 밀도."},
	{Key: "DayTimeSpeedRate", Label: "낮 속도 (DayTimeSpeedRate)", Help: "클수록 낮이 빨리 지나간다."},
	{Key: "NightTimeSpeedRate", Label: "밤 속도 (NightTimeSpeedRate)", Help: "클수록 밤이 빨리 지나간다."},
	{Key: "WorkSpeedRate", Label: "팰 작업 속도 (WorkSpeedRate)", Help: "제작·건설·채집 등 팰 노동 속도."},
	{Key: "CollectionDropRate", Label: "채집 드랍 배율 (CollectionDropRate)", Help: "나무·돌 등 채집 획득량."},
	{Key: "bEnablePlayerToPlayerDamage", Label: "플레이어 간 피해 (bEnablePlayerToPlayerDamage)", Help: "끄면 서로 때려도 데미지가 안 들어간다(PvP off)."},
	{Key: "bEnableFriendlyFire", Label: "아군 오사 (bEnableFriendlyFire)", Help: "길드원끼리 오사 허용 여부."},
	{Key: "RESTAPIEnabled", Label: "REST API 사용 (RESTAPIEnabled)", Help: "웹에서 플레이어 목록·공지·저장 등 원격 관리를 켠다."},
	{Key: "RCONEnabled", Label: "RCON 사용 (RCONEnabled)", Help: "콘솔 원격 명령(kick·ban 등)을 켠다."},
}
