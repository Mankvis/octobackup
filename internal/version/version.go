package version

var Number = "0.4.0"
var UserAgent string

func init() {
	UserAgent = "octobackup/" + Number
}
