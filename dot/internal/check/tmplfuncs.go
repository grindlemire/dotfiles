package check

import (
	"strings"
	"text/template"
)

// Function names chezmoi templates may call: chezmoi's own (including init
// and password-manager functions) and sprig's. Used only to parse templates
// when chezmoi isn't installed, so every stub does nothing.
const chezmoiFuncNames = `
abortTemplate comment completion decrypt deleteValueAtPath encrypt ensureLinePrefix eqFold exec exit
findExecutable findOneExecutable fromIni fromJson fromJsonc fromToml fromYaml
getRedirectedURL gitHubKeys gitHubLatestRelease gitHubLatestReleaseAssetURL gitHubLatestTag
gitHubReleaseAssetURL gitHubReleases gitHubTags glob hexDecode hexEncode include includeTemplate
ioreg isExecutable joinPath jq lookPath lstat mozillaInstallHash output outputList pruneEmptyDicts
quoteList replaceAllRegex setValueAtPath stat toIni toJson toJsonc toPrettyJson toString toStrings
toToml toYaml warnf writeToStdout stdinIsATTY
promptBool promptBoolOnce promptChoice promptChoiceOnce promptInt promptIntOnce
promptMultichoice promptMultichoiceOnce promptString promptStringOnce
awsSecretsManager awsSecretsManagerRaw azureKeyVault bitwarden bitwardenAttachment
bitwardenAttachmentByRef bitwardenFields bitwardenSecrets dashlaneNote dashlanePassword doppler
dopplerProjectJson ejsonDecrypt ejsonDecryptWithKey gopass gopassRaw hcpVaultSecret
hcpVaultSecretJson keepassxc keepassxcAttachment keepassxcAttribute keeper keeperDataFields
keeperFindPassword keyring lastpass lastpassRaw onepassword onepasswordDetailsFields
onepasswordDocument onepasswordItemFields onepasswordRead onepasswordSDKItemsGet
onepasswordSDKSecretsResolve pass passFields passRaw passhole protonPass protonPassJSON rbw
rbwFields secret secretJSON vault
`

const sprigFuncNames = `
hello ago date date_in_zone date_modify dateInZone dateModify duration durationRound htmlDate
htmlDateInZone must_date_modify mustDateModify mustToDate now toDate unixEpoch
abbrev abbrevboth trunc trim upper lower title untitle substr repeat trimall trimAll trimSuffix
trimPrefix nospace initials randAlphaNum randAlpha randAscii randNumeric swapcase shuffle
snakecase camelcase kebabcase wrap wrapWith contains hasPrefix hasSuffix quote squote cat indent
nindent replace plural sha1sum sha256sum sha512sum adler32sum atoi int64 int float64 seq toDecimal
split splitList splitn until untilStep add1 add sub div mod mul randInt add1f addf subf divf
mulf biggest max min maxf minf ceil floor round join sortAlpha default empty coalesce all any
compact mustCompact toRawJson mustFromJson mustToJson mustToPrettyJson mustToRawJson
ternary deepCopy mustDeepCopy typeOf typeIs typeIsLike kindOf kindIs deepEqual env expandenv
getHostByName base dir clean ext isAbs osBase osClean osDir osExt osIsAbs b64enc b64dec b32enc
b32dec tuple list dict get set unset hasKey pluck keys pick omit merge mergeOverwrite mustMerge
mustMergeOverwrite values append push mustAppend mustPush prepend mustPrepend first mustFirst
rest mustRest last mustLast initial mustInitial reverse mustReverse uniq mustUniq without
mustWithout has mustHas slice mustSlice concat dig chunk mustChunk bcrypt htpasswd genPrivateKey
derivePassword buildCustomCert genCA genCAWithKey genSelfSignedCert genSelfSignedCertWithKey
genSignedCert genSignedCertWithKey encryptAES decryptAES randBytes uuidv4 semver semverCompare
fail regexMatch mustRegexMatch regexFindAll mustRegexFindAll regexFind mustRegexFind
regexReplaceAll mustRegexReplaceAll regexReplaceAllLiteral mustRegexReplaceAllLiteral
regexSplit mustRegexSplit regexQuoteMeta urlParse urlJoin
`

var stubFuncs = func() template.FuncMap {
	m := template.FuncMap{}
	stub := func(...any) any { return nil }
	for _, n := range strings.Fields(chezmoiFuncNames + sprigFuncNames) {
		m[n] = stub
	}
	return m
}()
