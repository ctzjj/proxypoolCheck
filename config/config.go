package config

import (
	"errors"
	"github.com/ghodss/yaml"
	"github.com/ssrlive/proxypool/pkg/tool"
	"io/ioutil"
	"os"
	"strings"
)

var configFilePath = "config.yaml"

type RuleProvidersConfig struct {
	ChinaDomain []string `json:"china_domain" yaml:"china_domain"`
	ChinaIP     []string `json:"china_ip" yaml:"china_ip"`
}

// ConfigOptions is a struct that represents config files
type ConfigOptions struct {
	ServerUrl             []string            `json:"server_url" yaml:"server_url"`
	Domain                string              `json:"domain" yaml:"domain"`
	Port                  string              `json:"port" yaml:"port"`
	Request               string              `json:"request" yaml:"request"`
	CronInterval          uint64              `json:"cron_interval" yaml:"cron_interval"`
	ShowRemoteSpeed       bool                `json:"show_remote_speed" yaml:"show_remote_speed"`
	HealthCheckTimeout    int                 `json:"healthcheck_timeout" yaml:"healthcheck_timeout"`
	HealthCheckConnection int                 `json:"healthcheck_connection" yaml:"healthcheck_connection"`
	HealthCheckURL        string              `json:"healthcheck_url" yaml:"healthcheck_url"`
	HealthCheckConfirmURL string              `json:"healthcheck_confirm_url" yaml:"healthcheck_confirm_url"`
	HealthCheckAttempts   int                 `json:"healthcheck_attempts" yaml:"healthcheck_attempts"`
	MetaLogLevel          string              `json:"meta_log_level" yaml:"meta_log_level"`
	SpeedTest             bool                `json:"speedtest" yaml:"speedtest"`
	SpeedConnection       int                 `json:"speed_connection" yaml:"speed_connection"`
	SpeedTimeout          int                 `json:"speed_timeout" yaml:"speed_timeout"`
	RetryWithProxy        bool                `json:"retry_with_proxy" yaml:"retry_with_proxy"`
	RetryMaxProxies       int                 `json:"retry_max_proxies" yaml:"retry_max_proxies"`
	ProxyPort             int                 `json:"proxy_port" yaml:"proxy_port"`
	RouteStrategy         string              `json:"route_strategy" yaml:"route_strategy"`
	RuleProviders         RuleProvidersConfig `json:"rule_providers" yaml:"rule_providers"`
}

var Config ConfigOptions

// Parse Config file
func Parse(path string) error {
	if path == "" {
		path = configFilePath
	} else {
		configFilePath = path
	}
	fileData, err := ReadFile(path)
	if err != nil {
		return err
	}
	Config = ConfigOptions{}
	err = yaml.Unmarshal(fileData, &Config)
	if err != nil {
		return err
	}
	// set default
	if Config.ServerUrl == nil {
		return errors.New("config error: no server url")
	}
	if Config.Domain == "" {
		Config.Domain = "127.0.0.1"
	}
	if Config.Port == "" {
		Config.Port = "80"
	}
	if Config.CronInterval == 0 {
		Config.CronInterval = 15
	}
	if Config.Request == "" {
		Config.Request = "http"
	}
	if Config.HealthCheckTimeout == 0 {
		Config.HealthCheckTimeout = 5
	}
	if Config.HealthCheckConnection == 0 {
		Config.HealthCheckConnection = 100
	}
	if Config.HealthCheckURL == "" {
		Config.HealthCheckURL = "http://www.gstatic.com/generate_204"
	}
	if Config.HealthCheckConfirmURL == "" {
		Config.HealthCheckConfirmURL = "https://www.gstatic.com/generate_204"
	}
	if Config.HealthCheckAttempts == 0 {
		Config.HealthCheckAttempts = 2
	}
	if Config.MetaLogLevel == "" {
		Config.MetaLogLevel = "silent"
	}
	if Config.SpeedConnection == 0 {
		Config.SpeedConnection = 15
	}
	if Config.SpeedTimeout == 0 {
		Config.SpeedTimeout = 10
	}
	if Config.RetryMaxProxies == 0 {
		Config.RetryMaxProxies = 10
	}
	if Config.ProxyPort == 0 {
		Config.ProxyPort = 7890
	}
	if Config.RouteStrategy == "" {
		Config.RouteStrategy = "china_bypass"
	}
	if len(Config.RuleProviders.ChinaDomain) == 0 {
		Config.RuleProviders.ChinaDomain = []string{
			"https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Clash/China/China_Domain.txt",
		}
	}
	if len(Config.RuleProviders.ChinaIP) == 0 {
		Config.RuleProviders.ChinaIP = []string{
			"https://raw.githubusercontent.com/17mon/china_ip_list/master/china_ip_list.txt",
		}
	}
	return nil
}

// 从本地文件或者http链接读取配置文件内容
func ReadFile(path string) ([]byte, error) {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		resp, err := tool.GetHttpClient().Get(path)
		if err != nil {
			return nil, errors.New("config file http get fail")
		}
		defer resp.Body.Close()
		return ioutil.ReadAll(resp.Body)
	} else {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return nil, err
		}
		return ioutil.ReadFile(path)
	}
}
